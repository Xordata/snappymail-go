package api

// Admin panel: authentication (smadmin cookie), settings actions,
// password update, info, QR code, cache purge, backup, contracts parity
// with RainLoop\ActionsAdmin.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	qrcode "github.com/skip2/go-qrcode"

	"smgo/internal/config"
	"smgo/internal/contacts"
)

const (
	adminCookieName = "smadmin"
	appDummy        = "********"
	notifDomainExists     = 601
	notifInvalidPlugin    = 703
	notifUnsupportedPkg   = 704
	notifCantPluginConfig = 705
)

// AdminStore keeps admin panel session tokens (PHP: file cache SessionAdminKey).
type AdminStore struct {
	mu     sync.Mutex
	tokens map[string]time.Time
}

func NewAdminStore() *AdminStore {
	return &AdminStore{tokens: make(map[string]time.Time)}
}

func (st *AdminStore) Create() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	st.mu.Lock()
	st.tokens[tok] = time.Now()
	st.mu.Unlock()
	return tok
}

func (st *AdminStore) Valid(tok string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	exp, ok := st.tokens[tok]
	if !ok {
		return false
	}
	if time.Since(exp) > 24*time.Hour {
		delete(st.tokens, tok)
		return false
	}
	st.tokens[tok] = time.Now() // sliding
	return true
}

func (st *AdminStore) Delete(tok string) {
	st.mu.Lock()
	delete(st.tokens, tok)
	st.mu.Unlock()
}

func (st *AdminStore) Clear() {
	st.mu.Lock()
	st.tokens = make(map[string]time.Time)
	st.mu.Unlock()
}

func (s *Server) adminTokenFromRequest(r *http.Request) string {
	if ck, err := r.Cookie(adminCookieName); err == nil {
		return ck.Value
	}
	return ""
}

// isAdmin mirrors IsAdminLoggined(false).
func (s *Server) isAdmin(r *http.Request) bool {
	if !s.Cfg.AllowAdminPanel {
		return false
	}
	tok := s.adminTokenFromRequest(r)
	return tok != "" && s.admin.Valid(tok)
}

func (c *Ctx) requireAdmin() error {
	if !c.S.isAdmin(c.R) {
		return &APIError{NotifAuthError, "Auth error"}
	}
	return nil
}

// registerAdminActions wires the DoAdmin* handlers.
func (s *Server) registerAdminActions() {
	s.Register("AdminLogin", s.DoAdminLogin)
	s.Register("AdminLogout", s.DoAdminLogout)
	s.Register("AdminSettingsGet", s.DoAdminSettingsGet)
	s.Register("AdminSettingsSet", s.DoAdminSettingsSet)
	s.Register("AdminSettingsUpdate", s.DoAdminSettingsUpdate)
	s.Register("AdminPasswordUpdate", s.DoAdminPasswordUpdate)
	s.Register("AdminClearCache", s.DoAdminClearCache)
	s.Register("AdminInfo", s.DoAdminInfo)
	s.Register("AdminQRCode", s.DoAdminQRCode)
	s.Register("AdminUpgradeCore", s.DoAdminUpgradeCore)
	s.Register("AdminContactsTest", s.DoAdminContactsTest)
	s.registerAdminDomainActions()
	s.registerAdminPluginActions()
}

// DoAdminLogin checks security/admin_login + bcrypt password + optional TOTP.
func (s *Server) DoAdminLogin(c *Ctx) (any, error) {
	login := strings.TrimSpace(c.paramStr("Login"))
	pass := c.paramStr("Password")
	totp := c.paramStr("TOTP")
	cfg := s.Cfg

	ok := login != "" && pass != "" && cfg.AllowAdminPanel &&
		subtleCompare(login, cfg.AdminLogin) && bcryptPassword(cfg.AdminPassword, pass) &&
		(cfg.AdminTotp == "" || totpVerify(cfg.AdminTotp, totp))
	if !ok {
		// LoggerAuthHelper + loginErrorDelay parity
		if cfg.FaultDelaySec > 0 {
			time.Sleep(time.Duration(cfg.FaultDelaySec) * time.Second)
		}
		return nil, &APIError{NotifAuthError, "Auth error"}
	}

	tok := s.admin.Create()
	SetCookie(c.W, adminCookieName, tok, 0, cfg.CookieSameSite, s.cookieSecure(c.R))
	return s.AppData(c.Sess, c.R, true, true), nil
}

func (s *Server) DoAdminLogout(c *Ctx) (any, error) {
	if tok := s.adminTokenFromRequest(c.R); tok != "" {
		s.admin.Delete(tok)
	}
	SetCookie(c.W, adminCookieName, "0", -1, s.Cfg.CookieSameSite, s.cookieSecure(c.R))
	return true, nil
}

// DoAdminSettingsGet returns the full config in PHP jsonSerialize shape.
func (s *Server) DoAdminSettingsGet(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	j := s.Cfg.Eng.JSON()
	delete(j, "version")
	if sec, ok := j["logs"]; ok {
		sec["time_zone"] = []any{engineStr(s.Cfg.Eng, "logs", "time_zone"), "", config.Timezones}
	}
	if sec, ok := j["login"]; ok {
		sec["sign_me_auto"] = []any{engineStr(s.Cfg.Eng, "login", "sign_me_auto"),
			"This option allows webmail to remember the logged in user", []string{"DefaultOff", "DefaultOn", "Unused"}}
	}
	if sec, ok := j["defaults"]; ok {
		sec["view_images"] = []any{engineStr(s.Cfg.Eng, "defaults", "view_images"),
			"View external images", []string{"ask", "match", "always"}}
	}
	return j, nil
}

func engineStr(e *config.Engine, section, key string) string {
	return e.GetStr(section, key, "")
}

// DoAdminSettingsSet applies a raw {section:{key:value}} map (PHP parity).
func (s *Server) DoAdminSettingsSet(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	cfgMap, _ := c.P["config"].(map[string]any)
	for section, v := range cfgMap {
		if items, ok := v.(map[string]any); ok {
			for key, val := range items {
				s.Cfg.Eng.Set(section, key, val)
			}
		}
	}
	if err := s.saveConfig(); err != nil {
		return false, nil
	}
	return true, nil
}

type settingMap struct {
	param string
	sec   string
	key   string
	typ   string // string|int|bool|dummy
}

var adminSettingsMap = []settingMap{
	{"language", "webmail", "language", "string"},
	{"languageAdmin", "admin_panel", "language", "string"},
	{"Theme", "webmail", "theme", "string"},
	{"proxyExternalImages", "labs", "use_local_proxy_for_external_images", "bool"},
	{"autoVerifySignatures", "security", "auto_verify_signatures", "bool"},
	{"allowLanguagesOnSettings", "webmail", "allow_languages_on_settings", "bool"},
	{"allowLanguagesOnLogin", "login", "allow_languages_on_login", "bool"},
	{"attachmentLimit", "webmail", "attachment_size_limit", "int"},
	{"loginDefaultDomain", "login", "default_domain", "string"},
	{"contactsEnable", "contacts", "enable", "bool"},
	{"contactsSync", "contacts", "allow_sync", "bool"},
	{"contactsPdoDsn", "contacts", "pdo_dsn", "string"},
	{"contactsPdoUser", "contacts", "pdo_user", "string"},
	{"contactsPdoPassword", "contacts", "pdo_password", "dummy"},
	{"contactsMySQLSSLCA", "contacts", "mysql_ssl_ca", "string"},
	{"contactsMySQLSSLVerify", "contacts", "mysql_ssl_verify", "bool"},
	{"contactsMySQLSSLCiphers", "contacts", "mysql_ssl_ciphers", "string"},
	{"contactsSQLiteGlobal", "contacts", "sqlite_global", "bool"},
	{"contactsSuggestionsLimit", "contacts", "suggestions_limit", "int"},
	{"contactsPdoType", "contacts", "type", "string"},
	{"CapaAdditionalAccounts", "webmail", "allow_additional_accounts", "bool"},
	{"CapaIdentities", "webmail", "allow_additional_identities", "bool"},
	{"CapaAttachmentThumbnails", "interface", "show_attachment_thumbnail", "bool"},
	{"CapaThemes", "webmail", "allow_themes", "bool"},
	{"CapaUserBackground", "webmail", "allow_user_background", "bool"},
	{"capaGnuPG", "security", "gnupg", "bool"},
	{"capaOpenPGP", "security", "openpgp", "bool"},
	{"determineUserLanguage", "login", "determine_user_language", "bool"},
	{"determineUserDomain", "login", "determine_user_domain", "bool"},
	{"title", "webmail", "title", "string"},
	{"loadingDescription", "webmail", "loading_description", "string"},
	{"faviconUrl", "webmail", "favicon_url", "string"},
	{"pluginsEnable", "plugins", "enable", "bool"},
}

// DoAdminSettingsUpdate applies the settings form (PHP setConfigFromParams).
func (s *Server) DoAdminSettingsUpdate(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	for _, m := range adminSettingsMap {
		v, present := c.P[m.param]
		if !present {
			continue
		}
		switch m.typ {
		case "bool":
			s.Cfg.Eng.Set(m.sec, m.key, paramBool(map[string]any{m.key: v}, m.key))
		case "int":
			s.Cfg.Eng.Set(m.sec, m.key, v)
		case "dummy":
			if sv, _ := v.(string); sv != "" && sv != appDummy {
				s.Cfg.Eng.Set(m.sec, m.key, sv)
			}
		default:
			s.Cfg.Eng.Set(m.sec, m.key, fmt.Sprint(v))
		}
	}
	if err := s.saveConfig(); err != nil {
		return false, nil
	}
	return true, nil
}

// saveConfig stamps version and writes application.ini, then re-derives App.
func (s *Server) saveConfig() error {
	s.Cfg.Eng.SetVersion(s.Assets.Version, time.Now().UTC().Format(time.RFC1123))
	if err := s.Cfg.Eng.Save(); err != nil {
		return err
	}
	return s.Cfg.Reload()
}

// DoAdminPasswordUpdate verifies the current password, updates login/TOTP/password.
func (s *Server) DoAdminPasswordUpdate(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	pass := c.paramStr("Password")
	newPass := c.paramStr("newPassword")
	eng := s.Cfg.Eng
	if !bcryptPassword(eng.GetStr("security", "admin_password", ""), pass) {
		return false, nil
	}
	if login := strings.TrimSpace(c.paramStr("Login")); login != "" {
		eng.Set("security", "admin_login", login)
	}
	eng.Set("security", "admin_totp", c.paramStr("TOTP"))
	passfile := filepath.Join(s.Cfg.DataDir, "admin_password.txt")
	if newPass != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(newPass), bcrypt.DefaultCost)
		if err != nil {
			return false, nil
		}
		eng.Set("security", "admin_password", string(hash))
		if b, err := os.ReadFile(passfile); err == nil && strings.TrimSpace(string(b)) != newPass {
			_ = os.Remove(passfile)
		}
	}
	if err := s.saveConfig(); err != nil {
		return false, nil
	}
	weak := false
	if _, err := os.Stat(passfile); err == nil {
		weak = true
	}
	return map[string]any{"Weak": weak}, nil
}

// DoAdminClearCache purges the file cache (PHP Cacher GC + RecRmDir).
func (s *Server) DoAdminClearCache(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(filepath.Join(s.Cfg.DataDir, "cache"))
	s.admin.Clear()
	return true, nil
}

// --- TOTP (SnappyMail\TOTP parity: SHA1, 6 digits, +/-1 step) ---

func totpVerify(secret, code string) bool {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil || len(key) == 0 {
		return false
	}
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return false
	}
	step := time.Now().Unix() / 30
	for i := int64(-1); i <= 1; i++ {
		buf := make([]byte, 8)
		v := uint64(step + i)
		for j := 7; j >= 0; j-- {
			buf[j] = byte(v)
			v >>= 8
		}
		mac := hmac.New(sha1.New, key)
		mac.Write(buf)
		h := mac.Sum(nil)
		off := h[len(h)-1] & 0x0F
		val := (int(h[off]&0x7F) << 24) | (int(h[off+1]) << 16) | (int(h[off+2]) << 8) | int(h[off+3])
		if fmt.Sprintf("%06d", val%1000000) == code {
			return true
		}
	}
	return false
}

func subtleCompare(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}

func bcryptPassword(hash, pass string) bool {
	if hash == "" || pass == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pass)) == nil
}

// --- AdminQRCode ---

// DoAdminQRCode renders the TOTP provisioning URI as unicode-block QR
// (PHP QRCode::__toString parity; go-qrcode ToString matches the charset).
func (s *Server) DoAdminQRCode(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	user := c.paramStr("username")
	secret := c.paramStr("TOTP")
	issuer := s.Cfg.Eng.GetStr("webmail", "title", "SnappyMail")
	enc := func(v string) string {
		return strings.ReplaceAll(strings.ReplaceAll(v, " ", "%20"), ":", "%3A")
	}
	data := fmt.Sprintf("otpauth://totp/%s:%s?secret=%s&issuer=%s", enc(issuer), enc(user), secret, enc(issuer))
	qr, err := qrcode.New(data, qrcode.Medium)
	if err != nil {
		return false, nil
	}
	return qr.ToString(false), nil
}

// --- AdminInfo ---

var coreInfoCache struct {
	mu        sync.Mutex
	when      time.Time
	version   string
	warnings  []string
	fetchFail bool
}

func latestCoreVersion() (string, []string) {
	coreInfoCache.mu.Lock()
	defer coreInfoCache.mu.Unlock()
	if time.Since(coreInfoCache.when) < time.Hour {
		return coreInfoCache.version, coreInfoCache.warnings
	}
	coreInfoCache.when = time.Now()
	coreInfoCache.version = ""
	coreInfoCache.warnings = nil
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get("https://api.github.com/repos/the-djmaze/snappymail/releases/latest")
	if err != nil {
		coreInfoCache.fetchFail = true
		return "", nil
	}
	defer resp.Body.Close()
	var data struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil || data.TagName == "" {
		coreInfoCache.fetchFail = true
		return "", nil
	}
	coreInfoCache.version = strings.TrimPrefix(data.TagName, "v")
	return coreInfoCache.version, coreInfoCache.warnings
}

// versionCompare: -1 a<b, 0 equal, 1 a>b (numeric dot segments).
func versionCompare(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		av, bv := 0, 0
		if i < len(as) {
			av, _ = strconv.Atoi(strings.TrimLeft(as[i], "v"))
		}
		if i < len(bs) {
			bv, _ = strconv.Atoi(strings.TrimLeft(bs[i], "v"))
		}
		if av != bv {
			if av < bv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func (s *Server) DoAdminInfo(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	latest, warnings := latestCoreVersion()
	if warnings == nil {
		warnings = []string{}
	}
	phpRow := func(name string, loaded bool, version any) map[string]any {
		return map[string]any{"name": name, "loaded": loaded, "version": version}
	}
	list := []map[string]any{
		phpRow("Go "+runtime.Version(), true, runtime.Version()),
		phpRow("Go OS/Arch", true, runtime.GOOS+"/"+runtime.GOARCH),
		phpRow("goroutines", true, runtime.NumGoroutine()),
		phpRow("Crypt:", true, 0),
		phpRow("- crypto/tls (Go stdlib)", true, ""),
		phpRow("- bcrypt", true, ""),
		phpRow("- AES-CFB/CTR (Go stdlib)", true, ""),
		phpRow("Image processing:", false, 0),
		phpRow("- GD", false, ""),
		phpRow("- Imagick", false, ""),
	}
	writable := true
	if f, err := os.Stat(s.Cfg.DataDir); err != nil || !f.IsDir() {
		writable = false
	}
	coreWarnings := []string{}
	if !writable {
		coreWarnings = append(coreWarnings, "Can not write into: "+s.Cfg.DataDir)
	}
	return map[string]any{
		"system": map[string]any{"load": nil},
		"core": map[string]any{
			"updatable":     false,
			"warning":       false,
			"version":       latest,
			"versionCompare": versionCompare(s.Assets.Version, latest),
			"warnings":      coreWarnings,
		},
		"php": list,
	}, nil
}

// DoAdminUpgradeCore: the Go port cannot self-update.
func (s *Server) DoAdminUpgradeCore(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	return false, nil
}

// DoAdminContactsTest — PHP DoAdminContactsTest: persist the submitted
// connection settings, then probe the SQLite address book database.
func (s *Server) DoAdminContactsTest(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	eng := s.Cfg.Eng
	if v, ok := c.P["PdoDsn"]; ok {
		eng.Set("contacts", "pdo_dsn", fmt.Sprint(v))
	}
	if v, ok := c.P["PdoUser"]; ok {
		eng.Set("contacts", "pdo_user", fmt.Sprint(v))
	}
	if v, ok := c.P["PdoPassword"]; ok && fmt.Sprint(v) != appDummy {
		eng.Set("contacts", "pdo_password", fmt.Sprint(v))
	}
	// The Go port only ships the embedded SQLite driver (validPdoType parity:
	// unknown drivers fall back to sqlite).
	eng.Set("contacts", "type", "sqlite")
	if v, ok := c.P["MySQLSSLCA"]; ok {
		eng.Set("contacts", "mysql_ssl_ca", fmt.Sprint(v))
	}
	if v, ok := c.P["MySQLSSLVerify"]; ok {
		eng.Set("contacts", "mysql_ssl_verify", paramBool(c.P, "MySQLSSLVerify"))
		_ = v
	}
	if v, ok := c.P["MySQLSSLCiphers"]; ok {
		eng.Set("contacts", "mysql_ssl_ciphers", fmt.Sprint(v))
	}
	if v, ok := c.P["SQLiteGlobal"]; ok {
		eng.Set("contacts", "sqlite_global", paramBool(c.P, "SQLiteGlobal"))
		_ = v
	}
	_ = eng.Save()

	// PHP builds PdoAddressBook without an account here: the global file wins.
	msg := contacts.Test(filepath.Join(s.Cfg.DataDir, "AddressBook.sqlite"))
	return map[string]any{"Result": msg == "", "Message": msg}, nil
}

// --- Backup (?/admin/Backup route, PHP DoAdminBackup parity) ---

// handleAdminBackup streams a tar.gz of the _data_ tree (cache excluded).
func (s *Server) handleAdminBackup(w http.ResponseWriter, r *http.Request) {
	if !s.isAdmin(r) {
		http.Error(w, "Auth error", http.StatusForbidden)
		return
	}
	root := filepath.Dir(filepath.Dir(s.Cfg.DataDir)) // dir containing _data_
	dataDir := filepath.Join(root, "_data_")
	tmp, err := os.CreateTemp("", "smgo-backup-*.tar.gz")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	if err := writeTarGz(tmp, dataDir, root); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := "backup-" + time.Now().Format("20060102150405") + ".tar.gz"
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(mustSize(tmp), 10))
	_, _ = io.Copy(w, tmp)
}

func mustSize(f *os.File) int64 {
	st, _ := f.Stat()
	if st == nil {
		return 0
	}
	return st.Size()
}
