package api

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"smgo/internal/gpgx"
)

// detectClientLanguage picks the first supported language from Accept-Language.
func (s *Server) detectClientLanguage(r *http.Request, admin bool) string {
	langs := s.Assets.Languages(admin)
	has := func(code string) bool {
		for _, l := range langs {
			if l == code {
				return true
			}
		}
		return false
	}
	for _, part := range strings.Split(r.Header.Get("Accept-Language"), ",") {
		code := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if code == "" {
			continue
		}
		short := strings.ToLower(strings.ReplaceAll(code, "_", "-"))
		if has(short) {
			return short
		}
		if i := strings.Index(short, "-"); i > 0 && has(short[:i]) {
			return short[:i]
		}
	}
	return ""
}

// randomAdminPassword mirrors PHP: substr(base64(random_bytes(16)),0,12).
func randomAdminPassword() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)[:12]
}

var _ = time.Now // keep time import when helpers evolve

// ensureSession returns the session or creates an anonymous one (cookie issued).
func (s *Server) ensureSession(w http.ResponseWriter, r *http.Request) *Session {
	if sess := s.sessions.FromRequest(r); sess != nil {
		return sess
	}
	sess := s.sessions.New()
	SetCookie(w, "smaccount", sess.ID, 0, s.Cfg.CookieSameSite, s.cookieSecure(r))
	return sess
}

// ---- index ----

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request, admin bool) {
	tpl, err := s.Assets.Read("app/templates/Index.html")
	if err != nil {
		http.Error(w, "Index.html missing", 500)
		return
	}
	lang := s.Cfg.Language
	if admin {
		lang = s.adminLanguage()
	} else if acc := s.AccountFromRequest(r); acc != nil {
		// PHP GetLanguage: logged-in user's settings "language" wins
		lang = str(s.loadSettingsDir(acc.StoreDir, "settings"), "language", lang)
	}
	theme := s.Cfg.Theme
	if admin {
		theme = "Default"
	} else if acc := s.AccountFromRequest(r); acc != nil && s.Cfg.AllowThemes {
		// PHP GetTheme: logged-in user's settings_local Theme wins
		theme = str(s.loadSettingsDir(acc.LocalDir, "settings_local"), "Theme", theme)
	}
	if !s.Assets.HasTheme(theme) {
		theme = s.Cfg.Theme
		if !s.Assets.HasTheme(theme) {
			theme = "Default"
		}
	}

	appCss := "app.min.css"
	if admin {
		appCss = "admin.min.css"
	}
	sriAttr := ""
	if h, ok := s.Assets.SRI[appCss]; ok {
		sriAttr = ` integrity="` + h + `"`
	}

	bootCss, _ := s.Assets.Read("static/css/boot.min.css")
	bootJs, _ := s.Assets.Read("static/js/min/boot.min.js")
	wp := webPathFor(r)
	themeCss := s.Assets.ThemeCSS(wp, theme)

	appleIcon := s.Assets.WebStaticPath(wp, "apple-touch-icon.png")
	repl := map[string]string{
		"{{BaseAppThemeName}}":         theme,
		"{{BaseAppFaviconPngLinkTag}}": `<link type="image/png" rel="shortcut icon" href="` + appleIcon + `">`,
		"{{BaseAppFaviconTouchLinkTag}}": `<link type="image/png" rel="apple-touch-icon" href="` + appleIcon + `">`,
		"{{BaseAppManifestLink}}":      s.Assets.WebStaticPath(wp, "manifest.json"),
		"{{BaseFavIconSvg}}":           s.Assets.WebStaticPath(wp, "favicon.svg"),
		"{{LoadingDescriptionEsc}}":    html.EscapeString(s.Cfg.LoadingDescription),
		"{{BaseAppAdmin}}":             boolInt(admin),
		"{{BaseAppBootCss}}":           string(bootCss),
		"{{BaseAppBootScript}}":        string(bootJs),
		"{{BaseAppMainCssLink}}":       s.Assets.WebStaticPath(wp, "css/"+appCss),
		"{{BaseAppMainCssSri}}":        sriAttr,
		"{{BaseAppThemeCss}}":          themeCss,
		"{{BaseLanguage}}":             s.Assets.CompileLanguage(lang, admin),
		"{{BaseTemplates}}":            s.Assets.CompileTemplates(admin),
		"{{NO_SCRIPT_DESC}}":           nl2br(s.Assets.StaticI18N(lang, "NO_SCRIPT_TITLE") + "\n" + s.Assets.StaticI18N(lang, "NO_SCRIPT_DESC")),
		"{{NO_COOKIE_TITLE}}":          s.Assets.StaticI18N(lang, "NO_COOKIE_TITLE"),
		"{{NO_COOKIE_DESC}}":           s.Assets.StaticI18N(lang, "NO_COOKIE_DESC"),
		"{{BAD_BROWSER_TITLE}}":        s.Assets.StaticI18N(lang, "BAD_BROWSER_TITLE"),
		"{{BAD_BROWSER_DESC}}":         nl2br(s.Assets.StaticI18N(lang, "BAD_BROWSER_DESC")),
	}
	out := replaceAll(string(tpl), repl)
	out = strings.ReplaceAll(out, "samesite=strict", "samesite="+strings.ToLower(s.Cfg.CookieSameSite))

	// PHP Service.php:235-237: per-request script nonce + CSP headers on the index
	nonce := newNonce()
	out = strings.ReplaceAll(out, `nonce=""`, `nonce="`+nonce+`"`)
	s.getCSP(nonce).setHeaders(w, webPathFor(r))

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Write([]byte(out))
}

func (s *Server) adminLanguage() string {
	return "ru" // admin_panel/language
}

func nl2br(s string) string { return strings.ReplaceAll(s, "\n", "<br>\n") }
func boolInt(b bool) string  { if b { return "1" }; return "0" }

func replaceAll(s string, repl map[string]string) string {
	for k, v := range repl {
		s = strings.ReplaceAll(s, k, v)
	}
	return s
}

// ---- lang ----

func (s *Server) handleLang(w http.ResponseWriter, r *http.Request, segs []string) {
	// ?/Lang/0/App/<lang>/<version>/ — PHP ServiceLang: aPaths[2]=App|Admin,
	// aPaths[3]=language; anything after (version) is a cache-buster.
	admin := false
	lang := ""
	for i, seg := range segs {
		if seg == "Admin" || seg == "App" {
			admin = seg == "Admin"
			if i+1 < len(segs) && segs[i+1] != "" {
				lang = segs[i+1]
			}
		}
	}
	if lang == "" && len(segs) > 0 {
		// legacy shape without App/Admin marker
		last := segs[len(segs)-1]
		if last != "" && last != "0" {
			lang = last
		}
	}
	if lang == "" {
		lang = s.Cfg.Language
	}
	// PHP ValidateLanguage: unknown code falls back to config default
	found := false
	for _, l := range s.Assets.Languages(admin) {
		if l == lang {
			found = true
			break
		}
	}
	if !found {
		lang = s.Cfg.Language
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Write([]byte(s.Assets.CompileLanguage(lang, admin)))
}

// ---- appdata ----

// loadSettings reads storage/<domain>/<user>/<file> JSON map.
func (s *Server) loadSettings(domain, user, file string) map[string]any {
	return s.loadSettingsDir(s.Cfg.UserDir(domain, user), file)
}

// loadSettingsDir reads <dir>/<file> JSON map.
func (s *Server) loadSettingsDir(dir, file string) map[string]any {
	path := filepath.Join(dir, file)
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	m := map[string]any{}
	json.Unmarshal(b, &m)
	return m
}

// saveSettingsDir writes <dir>/<file> JSON map.
func (s *Server) saveSettingsDir(dir, file string, m map[string]any) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(m)
	return os.WriteFile(filepath.Join(dir, file), b, 0o600)
}

// saveSettings writes storage/<domain>/<user>/<file> JSON map.
func (s *Server) saveSettings(domain, user, file string, m map[string]any) error {
	return s.saveSettingsDir(s.Cfg.UserDir(domain, user), file, m)
}

func str(m map[string]any, key, def string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return def
}

func num(m map[string]any, key string, def int) int {
	if v, ok := m[key].(float64); ok {
		return int(v)
	}
	return def
}

func boolean(m map[string]any, key string, def bool) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return def
}

func accountHash(email, imapUser, salt string) string {
	h := sha1.New()
	fmt.Fprintf(h, "%s%s%s", email, salt, imapUser)
	return hex.EncodeToString(h.Sum(nil))
}

// pluginsAppData renders appdata["Plugins"] (PHP Manager::InitAppData).
func pluginsAppData(s *Server) any {
	m := s.Assets.PluginsAppData()
	if len(m) == 0 {
		return []any{}
	}
	return m
}

// pluginsLink mirrors Actions::AppData PluginsLink ('Plugins/0/<Scope>/<etag>/').
func pluginsLink(s *Server, admin bool) string {
	if !s.Assets.HavePluginsJS() {
		return ""
	}
	scope := "User"
	if admin {
		scope = "Admin"
	}
	return "Plugins/0/" + scope + "/" + md5hex(s.Assets.PluginsHash()+s.Assets.Version) + "/"
}

// AppData builds the bootstrap payload (Actions::AppData).
func (s *Server) AppData(sess *Session, r *http.Request, admin bool, adminAuthed bool) map[string]any {
	cfg := s.Cfg
	token := ""
	if sess != nil {
		token = sess.Token
	}
	res := map[string]any{
		"Auth":               false,
		"title":              cfg.Title,
		"loadingDescription": cfg.LoadingDescription,
		"Plugins":            pluginsAppData(s),
		"System": map[string]any{
			"version":        s.Assets.Version,
			"token":          token,
			"languages":      s.Assets.Languages(admin),
			"webPath":        webPathFor(r),
			"webVersionPath": s.Assets.WebVersionPath(webPathFor(r)),
		},
		"allowLanguagesOnLogin": true,
	}

	language := cfg.Language
	clientLang := language

	if admin {
		// RainLoop\ActionsAdmin::AdminAppData contract
		eng := cfg.Eng
		adminBlock := map[string]any{
			"host":    cfg.AdminPanelHost != "",
			"path":    defaultStr(cfg.AdminPanelKey, "admin"),
			"allowed": cfg.AllowAdminPanel,
		}
		res["Auth"] = adminAuthed
		if adminAuthed {
			res["adminLogin"] = cfg.AdminLogin
			res["adminTOTP"] = cfg.AdminTotp
			res["pluginsEnable"] = cfg.PluginsEnable
			res["loginDefaultDomain"] = cfg.DefaultDomain
			res["determineUserLanguage"] = eng.GetBool("login", "determine_user_language", true)
			res["determineUserDomain"] = eng.GetBool("login", "determine_user_domain", false)
			res["supportedPdoDrivers"] = []string{"sqlite"}
			res["contactsEnable"] = eng.GetBool("contacts", "enable", false)
			res["contactsSync"] = eng.GetBool("contacts", "allow_sync", false)
			res["contactsPdoType"] = eng.GetStr("contacts", "type", "sqlite")
			res["contactsPdoDsn"] = eng.GetStr("contacts", "pdo_dsn", "")
			res["contactsPdoUser"] = eng.GetStr("contacts", "pdo_user", "")
			res["contactsPdoPassword"] = appDummy
			res["contactsMySQLSSLCA"] = eng.GetStr("contacts", "mysql_ssl_ca", "")
			res["contactsMySQLSSLVerify"] = eng.GetBool("contacts", "mysql_ssl_verify", true)
			res["contactsMySQLSSLCiphers"] = eng.GetStr("contacts", "mysql_ssl_ciphers", "")
			res["contactsSQLiteGlobal"] = eng.GetBool("contacts", "sqlite_global", false)
			res["contactsSuggestionsLimit"] = eng.GetInt("contacts", "suggestions_limit", 20)
			res["faviconUrl"] = eng.GetStr("webmail", "favicon_url", "")
			weak := false
			if _, err := os.Stat(filepath.Join(cfg.DataDir, "admin_password.txt")); err == nil {
				weak = true
			}
			res["weakPassword"] = weak
			adminBlock["language"] = eng.GetStr("admin_panel", "language", "en")
			adminBlock["languages"] = s.Assets.Languages(true)
			adminBlock["clientLanguage"] = s.detectClientLanguage(r, true)
			res["gnupg"] = nil
		} else {
			// PHP: generate a weak admin password when none is configured
			if eng.GetStr("security", "admin_password", "") == "" {
				pass := randomAdminPassword()
				passfile := filepath.Join(cfg.DataDir, "admin_password.txt")
				_ = os.WriteFile(passfile, []byte(pass+"\n"), 0o644)
				hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
				if err == nil {
					eng.Set("security", "admin_password", string(hash))
					eng.SetVersion(s.Assets.Version, time.Now().UTC().Format(time.RFC1123))
					_ = eng.Save()
					_ = cfg.Reload()
				}
			}
		}
		res["Admin"] = adminBlock
		res["System"].(map[string]any)["themes"] = s.Assets.Themes()
		res["Theme"] = "Default"
		res["language"] = language
		res["clientLanguage"] = clientLang
		res["PluginsLink"] = pluginsLink(s, true)
		res["StaticLibsJs"] = s.Assets.WebStaticPath(webPathFor(r), "js/min/libs.min.js")
		res["StaticLibsJsSri"] = s.Assets.SRI["libs.min.js"]
		res["StaticAppJsSri"] = s.Assets.SRI["admin.min.js"]
		return res
	}

	if sess == nil || sess.Email == "" {
		res["DevEmail"] = ""
		res["DevPassword"] = ""
		res["signMe"] = signMeToInt(cfg.SignMeAuto)
		res["Theme"] = cfg.Theme
		res["language"] = language
		res["clientLanguage"] = clientLang
		res["PluginsLink"] = pluginsLink(s, false)
		res["StaticLibsJs"] = s.Assets.WebStaticPath(webPathFor(r), "js/min/libs.min.js")
		res["StaticLibsJsSri"] = s.Assets.SRI["libs.min.js"]
		res["StaticAppJsSri"] = s.Assets.SRI["app.min.js"]
		return res
	}

	// ---- authenticated ----
	acc, accErr := s.AccountFor(sess)
	if accErr != nil {
		acc = s.mainAccount(sess)
		sess.Current = ""
	}
	settings := s.loadSettingsDir(acc.StoreDir, "settings")
	settingsLocal := s.loadSettingsDir(acc.LocalDir, "settings_local")
	language = str(settings, "language", cfg.Language)

	res["Auth"] = true
	res["accountSignMe"] = false
	res["allowSpellcheck"] = cfg.Defaults["allow_spellcheck"] == "On"
	res["ViewHTML"] = cfg.Defaults["view_html"] != "Off"
	res["ViewImages"] = defaultStr(cfg.Defaults["view_images"], "ask")
	res["ViewImagesWhitelist"] = ""
	res["RemoveColors"] = false
	res["AllowStyles"] = false
	res["ListInlineAttachments"] = false
	res["CollapseBlockquotes"] = cfg.Defaults["collapse_blockquotes"] != "Off"
	res["MaxBlockquotesLevel"] = 0
	res["minFontSize"] = 5
	res["simpleAttachmentsList"] = false
	res["listGrouped"] = cfg.Defaults["mail_list_grouped"] == "On"
	res["MessagesPerPage"] = max(10, cfg.MessagesPerPage)
	res["messageNewWindow"] = false
	res["markdown"] = false
	res["messageReadAuto"] = true
	res["MessageReadDelay"] = cfg.MessageReadDelay
	res["MsgDefaultAction"] = numVal(cfg.Defaults["msg_default_action"], 1)
	res["SoundNotification"] = true
	res["NotificationSound"] = "new-mail"
	res["DesktopNotifications"] = true
	res["Layout"] = numVal(cfg.Defaults["view_layout"], 1)
	res["EditorDefaultType"] = strings.ReplaceAll(defaultStr(cfg.Defaults["view_editor_type"], "Html"), "Forced", "")
	res["editorWysiwyg"] = "Squire"
	res["UseCheckboxesInList"] = cfg.Defaults["view_use_checkboxes"] != "Off"
	res["showNextMessage"] = cfg.Defaults["view_show_next_message"] != "Off"
	res["AutoLogout"] = numVal(cfg.Defaults["autologout"], 30)
	res["keyPassForget"] = 15
	res["AllowDraftAutosave"] = cfg.Defaults["allow_draft_autosave"] != "Off"
	res["ContactsAutosave"] = cfg.Defaults["contacts_autosave"] != "Off"

	// getAccountData (Actions\Accounts::getAccountData)
	minRefresh := max(5, cfg.MinRefreshInterval)
	// System additions (PHP AppData authenticated block)
	attActions := []any{}
	if cfg.AttachmentsActions {
		attActions = append(attActions, "zip")
	}
	res["System"].(map[string]any)["allowAppendMessage"] = false
	res["System"].(map[string]any)["folderSpecLimit"] = 50
	res["System"].(map[string]any)["listPermanentFiltered"] = false
	res["System"].(map[string]any)["attachmentsActions"] = attActions
	res["System"].(map[string]any)["customLogoutLink"] = ""
	for k, v := range s.accountData(acc) {
		res[k] = v
	}
	if s.contactsEnabled() && s.Cfg.Eng.GetBool("contacts", "allow_sync", false) {
		data := s.readContactsSync(acc)
		if data == nil {
			data = map[string]any{"Mode": 0, "Url": "", "User": ""}
		}
		pw, _ := data["Password"].(string)
		delete(data, "PasswordHMAC")
		if pw == "" {
			data["Password"] = ""
		} else {
			data["Password"] = appDummy
		}
		data["Interval"] = max(20, min(320, s.Cfg.Eng.GetInt("contacts", "sync_interval", 20)))
		res["ContactsSync"] = data
	}

	sys := res["System"].(map[string]any)
	sys["allowAppendMessage"] = cfg.Labs["allow_message_append"] == "On"
	sys["folderSpecLimit"] = numVal(cfg.Labs["folders_spec_limit"], 50)
	sys["listPermanentFiltered"] = strings.TrimSpace(cfg.Imap["message_list_permanent_filter"]) != ""
	sys["attachmentsActions"] = []string{}
	if cfg.AttachmentsActions {
		sys["attachmentsActions"] = []string{"zip"}
	}
	sys["customLogoutLink"] = cfg.Labs["custom_logout_link"]

	// settings overrides
	res["hourCycle"] = str(settings, "hourCycle", "")
	// PHP: userBackground* only when capa UserBackground on; mailToEmail is a
	// one-shot mailto: prefill consumed from the smmailtoauth cookie.
	if s.Cfg.AllowUserBackground {
		res["userBackgroundName"] = str(settings, "UserBackgroundName", "")
		res["userBackgroundHash"] = str(settings, "UserBackgroundHash", "")
	}
	if v, ok := settings["MessagesPerPage"]; ok {
		res["MessagesPerPage"] = max(10, int(v.(float64)))
	}
	res["EditorDefaultType"] = strings.ReplaceAll(str(settings, "EditorDefaultType", res["EditorDefaultType"].(string)), "Forced", "")
	res["editorWysiwyg"] = str(settings, "editorWysiwyg", "Squire")
	res["requestReadReceipt"] = boolean(settings, "requestReadReceipt", false)
	res["requestDsn"] = boolean(settings, "requestDsn", false)
	res["requireTLS"] = boolean(settings, "requireTLS", false)
	res["pgpSign"] = boolean(settings, "pgpSign", false)
	res["pgpEncrypt"] = boolean(settings, "pgpEncrypt", false)
	res["allowSpellcheck"] = boolean(settings, "allowSpellcheck", res["allowSpellcheck"].(bool))
	res["ViewHTML"] = boolean(settings, "ViewHTML", res["ViewHTML"].(bool))
	res["ViewImages"] = str(settings, "ViewImages", res["ViewImages"].(string))
	res["ViewImagesWhitelist"] = str(settings, "ViewImagesWhitelist", "")
	res["RemoveColors"] = boolean(settings, "RemoveColors", false)
	res["AllowStyles"] = boolean(settings, "AllowStyles", false)
	res["ListInlineAttachments"] = boolean(settings, "ListInlineAttachments", false)
	res["CollapseBlockquotes"] = boolean(settings, "CollapseBlockquotes", res["CollapseBlockquotes"].(bool))
	res["MaxBlockquotesLevel"] = num(settings, "MaxBlockquotesLevel", 0)
	res["minFontSize"] = num(settings, "minFontSize", 5)
	res["simpleAttachmentsList"] = boolean(settings, "simpleAttachmentsList", false)
	res["listGrouped"] = boolean(settings, "listGrouped", res["listGrouped"].(bool))
	res["ContactsAutosave"] = boolean(settings, "ContactsAutosave", res["ContactsAutosave"].(bool))
	res["messageNewWindow"] = boolean(settings, "messageNewWindow", false)
	res["markdown"] = boolean(settings, "markdown", false)
	res["messageReadAuto"] = num(settings, "messageReadAuto", 1)
	res["MessageReadDelay"] = num(settings, "MessageReadDelay", cfg.MessageReadDelay)
	res["MsgDefaultAction"] = num(settings, "MsgDefaultAction", 1)
	res["SoundNotification"] = boolean(settings, "SoundNotification", true)
	res["NotificationSound"] = str(settings, "NotificationSound", "new-mail")
	res["DesktopNotifications"] = boolean(settings, "DesktopNotifications", true)
	res["UseCheckboxesInList"] = boolean(settings, "UseCheckboxesInList", res["UseCheckboxesInList"].(bool))
	res["showNextMessage"] = boolean(settings, "showNextMessage", res["showNextMessage"].(bool))
	res["AllowDraftAutosave"] = boolean(settings, "AllowDraftAutosave", res["AllowDraftAutosave"].(bool))
	res["AutoLogout"] = num(settings, "AutoLogout", 30)
	res["keyPassForget"] = num(settings, "keyPassForget", 15)
	res["Layout"] = num(settings, "Layout", res["Layout"].(int))
	res["Resizer4Width"] = num(settings, "Resizer4Width", 0)
	res["Resizer5Width"] = num(settings, "Resizer5Width", 0)
	res["Resizer5Height"] = num(settings, "Resizer5Height", 0)
	res["fontSansSerif"] = str(settings, "fontSansSerif", "")
	res["fontSerif"] = str(settings, "fontSerif", "")
	res["fontMono"] = str(settings, "fontMono", "")

	sounds := []string{}
	if entries, err := os.ReadDir(s.Assets.VersionPath("static/sounds")); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".mp3") {
				sounds = append(sounds, strings.TrimSuffix(e.Name(), ".mp3"))
			}
		}
	}
	res["newMailSounds"] = sounds

	res["proxyExternalImages"] = cfg.Labs["use_local_proxy_for_external_images"] == "On"
	res["autoVerifySignatures"] = false
	res["allowLanguagesOnSettings"] = cfg.AllowLanguagesOnSet
	res["minRefreshInterval"] = minRefresh
	res["Capa"] = s.Capa(sess)
	res["attachmentLimit"] = cfg.AttachmentSizeLimitMB * 1024 * 1024
	res["phpUploadSizes"] = map[string]string{
		"upload_max_filesize": fmt.Sprint(cfg.AttachmentSizeLimitMB) + "M",
		"post_max_size":       fmt.Sprint(cfg.AttachmentSizeLimitMB) + "M",
	}
	sys["themes"] = s.Assets.Themes()

	res["Theme"] = str(settingsLocal, "Theme", cfg.Theme)
	if !cfg.AllowThemes {
		res["Theme"] = cfg.Theme
	}
	res["language"] = language
	res["clientLanguage"] = clientLang
	res["PluginsLink"] = pluginsLink(s, false)
	res["StaticLibsJs"] = s.Assets.WebStaticPath(webPathFor(r), "js/min/libs.min.js")
	res["StaticLibsJsSri"] = s.Assets.SRI["libs.min.js"]
	res["StaticAppJsSri"] = s.Assets.SRI["app.min.js"]
	return res
}

// Capa builds the capabilities map.
func (s *Server) Capa(sess *Session) map[string]bool {
	dom := s.Domains.Resolve(sess.Email)
	sieveOn := dom != nil && dom.Sieve.Enabled != nil && *dom.Sieve.Enabled
	return map[string]bool{
		"AdditionalAccounts":  s.Cfg.AllowAdditionalAcc,
		"AttachmentThumbnails": s.Cfg.ShowAttachmentThumbnail,
		"AttachmentsActions":  s.Cfg.AttachmentsActions,
		"Contacts":            s.Cfg.ContactsEnable,
		"DangerousActions":    s.Cfg.DangerousActions,
		"GnuPG":               s.Cfg.Gnupg && gpgx.FindBinary() != "",
		"Identities":          s.Cfg.AllowAdditionalIdent,
		"OpenPGP":             s.Cfg.OpenPgp,
		"Sieve":               sieveOn,
		"Themes":              s.Cfg.AllowThemes,
		"UserBackground":      s.Cfg.AllowUserBackground,
		"Kolab":               false,
	}
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func signMeToInt(v string) int {
	switch v {
	case "DefaultOn":
		return 1
	case "Unused":
		return 2
	default:
		return 0
	}
}

func numVal(s string, def int) int {
	n, err := atoi(s)
	if err != nil {
		return def
	}
	return n
}

func atoi(s string) (int, error) {
	var n int
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
