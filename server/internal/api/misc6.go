package api

// Item-6 leftovers from the port audit: user background (UploadBackground route,
// ClearUserBackground action, Raw/UserBackground), CspReport, Mailto, Test and
// Sso service routes. PHP references: ServiceActions.php, Actions/Themes.php,
// Actions/User.php, Actions/Raw.php::RawUserBackground.

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"smgo/internal/cryptx"
)

// ---------------------------------------------------------------- background

// PHP StorageType::CONFIG 'background' file: storage/<domain>/<user>/config/background
func (s *Server) backgroundFile(acc *Account) string {
	return filepath.Join(acc.StoreDir, "config", "background")
}

type backgroundData struct {
	ContentType string `json:"ContentType"`
	Raw         string `json:"Raw"` // base64
}

func uploadEnvelope(action string, result any, code int, msg string) map[string]any {
	e := map[string]any{
		"Result": result, "ExceptionCode": 0, "Action": action, "epoch": time.Now().Unix(),
	}
	if msg != "" {
		e["code"] = code
		e["message"] = msg
	}
	return e
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

// handleUploadBackground — ServiceUploadBackground -> Themes::UploadBackground.
// Gate: webmail/allow_user_background (prod: Off). Size limit 1 MB (privateUpload arg).
func (s *Server) handleUploadBackground(w http.ResponseWriter, r *http.Request) {
	acc, err := cAccount(s, r)
	if err != nil {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "auth"))
		return
	}
	if !s.Cfg.AllowUserBackground {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 0, ""))
		return
	}
	const maxSize = 1024 * 1024
	if err := r.ParseMultipartForm(maxSize + 4096); err != nil {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "CONFIG_SIZE"))
		return
	}
	file, hdr, err := r.FormFile("uploader")
	if err != nil {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "EMPTY_FILE"))
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil || len(data) == 0 {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "EMPTY_FILE"))
		return
	}
	if len(data) > maxSize {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "CONFIG_SIZE"))
		return
	}
	// PHP whitelist: image/png, image/jpg, image/jpeg, image/webp (no gif)
	mt := http.DetectContentType(data[:min(512, len(data))])
	switch mt {
	case "image/png", "image/jpeg", "image/webp":
	default:
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "FILE_TYPE"))
		return
	}
	name := hdr.Filename
	if name == "" {
		name = "_"
	}
	raw := randHex(8) // PHP Sha1Rand: sha1(random + input)
	hsum := sha1.Sum([]byte(raw + name + s.Assets.Version + s.Cfg.Salt))
	hash := hex.EncodeToString(hsum[:])

	payload, _ := json.Marshal(backgroundData{ContentType: mt, Raw: base64.StdEncoding.EncodeToString(data)})
	if err := os.MkdirAll(filepath.Dir(s.backgroundFile(acc)), 0o700); err != nil {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "ON_SAVING"))
		return
	}
	if err := os.WriteFile(s.backgroundFile(acc), payload, 0o600); err != nil {
		writeJSON(w, uploadEnvelope("UploadBackground", false, 999, "ON_SAVING"))
		return
	}
	settings := s.loadSettingsDir(acc.StoreDir, "settings")
	settings["UserBackgroundName"] = name
	settings["UserBackgroundHash"] = hash
	_ = s.saveSettingsDir(acc.StoreDir, "settings", settings)

	writeJSON(w, uploadEnvelope("UploadBackground", map[string]any{"name": name, "hash": hash}, 0, ""))
}

// DoClearUserBackground — Actions/User.php parity.
func (s *Server) DoClearUserBackground(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	if !s.Cfg.AllowUserBackground {
		return false, nil // PHP FalseResponse
	}
	_ = os.Remove(s.backgroundFile(acc))
	settings := s.loadSettingsDir(acc.StoreDir, "settings")
	settings["UserBackgroundName"] = ""
	settings["UserBackgroundHash"] = ""
	return s.saveSettingsDir(acc.StoreDir, "settings", settings) == nil, nil
}

// rawUserBackground — Raw/UserBackground/<hash> sub-action (hash key content
// is not decoded; PHP only uses it for its page cache).
func (s *Server) rawUserBackground(w http.ResponseWriter, acc *Account) bool {
	b, err := os.ReadFile(s.backgroundFile(acc))
	if err != nil {
		return false
	}
	var bd backgroundData
	if json.Unmarshal(b, &bd) != nil || bd.ContentType == "" || bd.Raw == "" {
		return false
	}
	data, err := base64.StdEncoding.DecodeString(bd.Raw)
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", bd.ContentType)
	w.Header().Set("Content-Length", itoa(len(data)))
	w.Write(data)
	return true
}

// -------------------------------------------------------------------- mailto

const mailtoCookieName = "smmailtoauth"

// mailtoKey — PHP EncodeKeyValuesQ uses a session-token-derived key; the Go
// cookie is set pre-login (anonymous), so derive it from APP_SALT instead.
// The value is a non-sensitive prefill address, same trust level as PHP's.
func (s *Server) mailtoKey() string {
	sum := sha1.Sum([]byte(s.Cfg.Salt + "Qsmgo-mailto"))
	return hex.EncodeToString(sum[:])
}

// handleMailto — ServiceMailto: store ?to= in a cookie, redirect to './'.
func (s *Server) handleMailto(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	to := strings.TrimSpace(r.URL.Query().Get("to"))
	if strings.HasPrefix(strings.ToLower(to), "mailto:") {
		val, err := cryptx.EncryptUrlSafe(map[string]any{
			"Time":   float64(time.Now().UnixMilli()) / 1000.0,
			"MailTo": "MailTo",
			"To":     to,
		}, s.mailtoKey(), s.Cfg.Salt)
		if err == nil {
			SetCookie(w, mailtoCookieName, val, 0, "Lax", s.cookieSecure(r))
		}
	}
	http.Redirect(w, r, "./", http.StatusFound)
}

// mailToEmail — consumed in authenticated AppData (PHP Actions.php): read the
// cookie once, clear it, expose appdata.mailToEmail for the compose prefill.
func (s *Server) mailToEmail(w http.ResponseWriter, r *http.Request) string {
	ck, err := r.Cookie(mailtoCookieName)
	if err != nil || ck.Value == "" {
		return ""
	}
	SetCookie(w, mailtoCookieName, "", -1, "Lax", s.cookieSecure(r))
	v, ok := cryptx.DecryptUrlSafe(ck.Value, s.mailtoKey(), s.Cfg.Salt, "")
	if !ok {
		return ""
	}
	m, _ := v.(map[string]any)
	if m == nil || fmt.Sprint(m["MailTo"]) != "MailTo" {
		return ""
	}
	to, _ := m["To"].(string)
	return to
}

// ----------------------------------------------------------------- cspreport

// handleCspReport — ServiceCspReport: accept and log the report body.
func (s *Server) handleCspReport(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
	trimmed := strings.TrimSpace(string(body))
	// PHP CSP::logReport: 204; skip browser-extension noise (moz-extension)
	if trimmed != "" && !strings.Contains(trimmed, "moz-extension") {
		log.Printf("csp-report: %s", trimmed)
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------- test

// handleTest — ServiceTest/Integrity::test: admin-only diagnostic. PHP runs
// file-integrity HEAD checks; the Go build is a single binary, so report
// runtime facts instead (same audience, same content-type).
func (s *Server) handleTest(w http.ResponseWriter, r *http.Request) {
	if !s.isAdmin(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "smgo %s (%s %s/%s)\nuptime-go: %s\ndata: %s\n",
		s.Assets.Version, runtime.Version(), runtime.GOOS, runtime.GOARCH,
		time.Now().Format(time.RFC3339), s.Cfg.DataDir)
}

// ----------------------------------------------------------------------- sso

// handleSso — ServiceSso: ?sso&hash=<hash>; the hash is the key of a cacher
// entry holding Crypt::EncryptToJSON({Email,Password,Time,...}, hash).
// PHP failure paths all redirect to './'.
func (s *Server) handleSso(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	fail := func() { http.Redirect(w, r, "./", http.StatusFound) }
	hash := r.URL.Query().Get("hash")
	if hash == "" || strings.ContainsAny(hash, `/\`) || len(hash) > 128 {
		fail()
		return
	}
	// MailSo File cache: <private data>/cache/<key path>; KeyPathHelper::SsoCacherKey
	path := filepath.Join(s.Cfg.DataDir, "cache", "Sso", "Data", hash, "Login")
	b, err := os.ReadFile(path)
	if err != nil {
		fail()
		return
	}
	v, ok := cryptx.DecryptFromJSON(string(b), hash, s.Cfg.Salt, "")
	_ = os.Remove(path) // PHP deletes the entry after reading
	if !ok {
		fail()
		return
	}
	m, _ := v.(map[string]any)
	email, _ := m["Email"].(string)
	pass, _ := m["Password"].(string)
	ts, _ := m["Time"].(float64)
	if email == "" || pass == "" || (ts != 0 && float64(time.Now().Unix())-10 > ts) {
		fail()
		return
	}
	sess := s.sessions.FromRequest(r)
	ctx := &Ctx{W: w, R: r, S: s, P: Params{"Email": email, "Password": pass}, Sess: sess}
	if _, err := s.DoLogin(ctx); err != nil {
		fail()
		return
	}
	if opts, ok := m["AdditionalOptions"].(map[string]any); ok {
		if lang, _ := opts["language"].(string); lang != "" {
			acc, aerr := s.AccountFor(ctx.Sess)
			if aerr == nil {
				settings := s.loadSettingsDir(acc.StoreDir, "settings")
				if fmt.Sprint(settings["language"]) != lang {
					settings["language"] = lang
					_ = s.saveSettingsDir(acc.StoreDir, "settings", settings)
				}
			}
		}
	}
	fail() // PHP redirects to './' on success too
}