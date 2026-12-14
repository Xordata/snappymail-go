// Package api implements the SnappyMail-compatible HTTP layer:
// "?/segment" service routing, the JSON action dispatcher and response envelope.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"smgo/internal/assets"
	"smgo/internal/config"
)

// Notification error codes (RainLoop\Notifications).
const (
	NotifInvalidToken        = 101
	NotifAuthError           = 102
	NotifConnectionError     = 104
	NotifCryptKeyError       = 111
	NotifDomainNotAllowed    = 109
	NotifCantGetMessageList  = 201
	NotifCantGetMessage      = 202
	NotifCantDeleteMessage   = 203
	NotifCantMoveMessage     = 204
	NotifCantCopyMessage     = 205
	NotifCantSaveMessage     = 301
	NotifCantSendMessage     = 302
	NotifInvalidRecipients   = 303
	NotifCantGetFilters      = 352
	NotifCantCreateFolder    = 400
	NotifCantRenameFolder    = 401
	NotifCantDeleteFolder    = 402
	NotifCantDeleteNonEmpty = 405
	NotifAccountExists       = 801
	NotifAccountDoesNotExist = 802
	NotifAccountSwitchFailed = 803
	NotifMailServerError     = 901
	NotifInvalidInput        = 903
	NotifUnknownError        = 999
)

// Server holds all HTTP state.
type Server struct {
	Cfg          *config.App
	Domains      *config.Domains
	Assets       *assets.Assets
	HostOverride string // rewrite domain host "localhost" (for local testing)
	actions      map[string]ActionFunc
	sessions     *SessionStore
	admin        *AdminStore
}

// Params are the decoded POST parameters of an action call.
type Params map[string]any

// Ctx is passed to every action handler.
type Ctx struct {
	W    http.ResponseWriter
	R    *http.Request
	S    *Server
	P    Params
	Sess *Session
	Acc  *Account // non-nil for authenticated actions
}

// ActionFunc handles one Action=... call. Return value goes into Result;
// return (nil, &APIError{}) to produce an error envelope.
type ActionFunc func(c *Ctx) (any, error)

// APIError is a typed error carrying a SnappyMail notification code.
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string { return e.Msg }

// New builds the server.
func New(cfg *config.App, doms *config.Domains, ass *assets.Assets) *Server {
	s := &Server{
		Cfg:      cfg,
		Domains:  doms,
		Assets:   ass,
		actions:  make(map[string]ActionFunc),
		sessions: NewSessionStore(),
		admin:    NewAdminStore(),
	}
	s.registerActions()
	s.registerAdminActions()
	return s
}

// Register adds an action handler (Action name without "Do" prefix).
func (s *Server) Register(name string, fn ActionFunc) {
	s.actions[name] = fn
}

// isServiceName reports whether a first query segment names a service route.
func (s *Server) isServiceName(seg string) bool {
	switch strings.ToLower(seg) {
	case "json", "appdata", "adminappdata", "lang", "ping", "css",
		"upload", "uploadcontacts", "uploadbackground", "plugins", "proxyexternal",
		"raw", "backup", "cspreport", "mailto", "test", "sso", "filters":
		return true
	}
	return seg == s.Cfg.AdminPanelKey
}

// ServeHTTP routes "?/segment/..." service calls, everything else is static.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Server", "smgo")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	q := r.URL.RawQuery
	if q == "" {
		s.serveStaticOrIndex(w, r, false)
		return
	}
	// PHP Service.php: first segment before '&', then all q[] values appended
	// (leading "/" optional — the SPA uses both ?/Json/ and ?admin/Json/ forms;
	// anything that is not a known service name falls through to static files)
	base := q
	if i := strings.Index(q, "&"); i >= 0 {
		base = q[:i]
	}
	base = strings.Trim(strings.Trim(base, " "), "/")
	if vals, ok := r.URL.Query()["q[]"]; ok {
		for _, v := range vals {
			v = strings.Trim(strings.Trim(v, " "), "/")
			base += "/" + v
		}
	}
	segs := strings.Split(base, "/")

	// Without a leading slash this can only be a service call if the first
	// segment is a known service name; otherwise it is a static file query.
	if !strings.HasPrefix(q, "/") && !s.isServiceName(segs[0]) {
		s.serveStaticOrIndex(w, r, false)
		return
	}

	// admin panel prefix: ?/admin/...
	admin := false
	if len(segs) > 0 && segs[0] == s.Cfg.AdminPanelKey {
		admin = true
		segs = segs[1:]
	}
	if len(segs) == 0 || segs[0] == "" || strings.EqualFold(segs[0], "index") {
		s.handleIndex(w, r, admin)
		return
	}

	// PHP Service.php:115 — Sec-Fetch guard on every service except mailto
	svc := strings.ToLower(segs[0])
	if svc != "mailto" && s.isServiceName(svc) &&
		!secFetchMatchAnyRule(r, s.Cfg.Eng.GetStr("security", "secfetch_allow", "")) {
		denySecFetch(w, r)
		return
	}

	switch svc {
	case "json":
		s.handleJSON(w, r, segs, admin)
	case "appdata":
		s.handleAppData(w, r, admin)
	case "adminappdata":
		s.handleAppData(w, r, true)
	case "lang":
		s.handleLang(w, r, segs)
	case "ping":
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("Pong"))
	case "css":
		s.handleCss(w, r, segs)
	case "upload":
		s.handleUpload(w, r)
	case "uploadbackground":
		s.handleUploadBackground(w, r)
	case "cspreport":
		s.handleCspReport(w, r)
	case "mailto":
		s.handleMailto(w, r)
	case "test":
		s.handleTest(w, r)
	case "sso":
		s.handleSso(w, r)
	case "uploadcontacts":
		s.handleUploadContacts(w, r)
	case "plugins":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Write([]byte(s.Assets.CompilePluginsJS()))
	case "proxyexternal":
		s.handleProxyExternal(w, r, segs)
	case "filters":
		s.handleFiltersPage(w, r)
	case "raw":
		s.handleRaw(w, r, segs)
	case "backup":
		if admin {
			s.handleAdminBackup(w, r)
			return
		}
		http.Error(w, "unknown service: "+segs[0], http.StatusNotFound)
	default:
		http.Error(w, "unknown service: "+segs[0], http.StatusNotFound)
	}
}

func (s *Server) serveStaticOrIndex(w http.ResponseWriter, r *http.Request, admin bool) {
	p := r.URL.Path
	if p == "/" || p == "/index.php" || p == "/index.html" || p == "" {
		s.handleIndex(w, r, admin)
		return
	}
	root := strings.TrimRight(s.Assets.Root, `\/`)
	full := root + relPath(p)
	if st, err := os.Stat(full); err == nil && !st.IsDir() {
		// precompressed siblings as shipped in the release
		enc := r.Header.Get("Accept-Encoding")
		if strings.Contains(enc, "br") {
			if b, err := os.ReadFile(full + ".br"); err == nil {
				w.Header().Set("Content-Encoding", "br")
				w.Header().Set("Content-Type", contentType(full))
				w.Write(b)
				return
			}
		} else if strings.Contains(enc, "gzip") {
			if b, err := os.ReadFile(full + ".gz"); err == nil {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Type", contentType(full))
				w.Write(b)
				return
			}
		}
		http.ServeFile(w, r, full)
		return
	}
	http.NotFound(w, r)
}

func relPath(p string) string {
	return strings.ReplaceAll("/"+strings.Trim(p, "/"), "/", string(os.PathSeparator))
}

func contentType(path string) string {
	switch {
	case strings.HasSuffix(path, ".js"):
		return "application/javascript; charset=utf-8"
	case strings.HasSuffix(path, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(path, ".json"):
		return "application/json"
	case strings.HasSuffix(path, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(path, ".png"):
		return "image/png"
	default:
		return "application/octet-stream"
	}
}

// ---- JSON dispatcher ----

type envelope struct {
	Result            any    `json:"Result"`
	Code              *int   `json:"code,omitempty"`
	Message           string `json:"message,omitempty"`
	MessageAdditional string `json:"messageAdditional,omitempty"`
	ExceptionCode     int    `json:"ExceptionCode"`
	Action            string `json:"Action"`
	Epoch             int64  `json:"epoch"`
	extras            map[string]any
}

func (e envelope) MarshalJSON() ([]byte, error) {
	m := map[string]any{
		"Result":        e.Result,
		"ExceptionCode": e.ExceptionCode,
		"Action":        e.Action,
		"epoch":         e.Epoch,
	}
	if e.Code != nil {
		m["code"] = *e.Code
	}
	if e.Message != "" {
		m["message"] = e.Message
	}
	if e.MessageAdditional != "" {
		m["messageAdditional"] = e.MessageAdditional
	}
	for k, v := range e.extras {
		m[k] = v
	}
	return json.Marshal(m)
}

func (s *Server) writeEnvelope(w http.ResponseWriter, action string, result any, apiErr *APIError) {
	env := envelope{Action: action, Epoch: time.Now().Unix()}
	if rwe, ok := result.(resultWithExtras); ok {
		env.Result = rwe.Result
		env.extras = rwe.Extras
	} else {
		env.Result = result
	}
	if apiErr != nil {
		code := apiErr.Code
		env.Code = &code
		env.Message = apiErr.Msg
		env.Result = false
	} else if b, ok := env.Result.(bool); ok && !b {
		// PHP DefaultResponse(false): code:0 + message:'' are always present
		zero := 0
		env.Code = &zero
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	_ = json.NewEncoder(w).Encode(env)
}

func (s *Server) handleJSON(w http.ResponseWriter, r *http.Request, segs []string, admin bool) {
	action := ""
	if len(segs) > 2 {
		action = segs[2] // GET: ?/Json/0/<Action>/<RawKey>
	}
	params := make(Params)
	if r.Method != http.MethodPost && len(segs) > 3 {
		params["RawKey"] = segs[3]
	}

	if r.Method == http.MethodPost {
		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "application/json") {
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
				s.writeEnvelope(w, action, nil, &APIError{NotifInvalidInput, "invalid JSON body"})
				return
			}
		} else if strings.HasPrefix(ct, "multipart/form-data") {
			// Go's ParseForm does NOT parse multipart bodies; parse explicitly so
			// text fields (Action, folder, ...) land in params and FormFile works.
			if err := r.ParseMultipartForm(32 << 20); err == nil {
				for k, v := range r.PostForm {
					if len(v) == 1 {
						params[k] = v[0]
					} else {
						params[k] = v
					}
				}
			}
		} else {
			if err := r.ParseForm(); err == nil {
				for k, v := range r.PostForm {
					if len(v) == 1 {
						params[k] = v[0]
					} else {
						params[k] = v
					}
				}
			}
		}
		if a, ok := params["Action"].(string); ok && a != "" {
			action = a
		}
	}
	if action == "" {
		s.writeEnvelope(w, action, nil, &APIError{NotifInvalidInput, "Action unknown"})
		return
	}

	fn, ok := s.actions[action]
	if !ok {
		s.writeEnvelope(w, action, nil, &APIError{NotifInvalidInput, "unknown action: " + action})
		return
	}
	// PHP parity: DoAdmin* methods exist only on the admin dispatcher class.
	if !admin && strings.HasPrefix(action, "Admin") {
		s.writeEnvelope(w, action, nil, &APIError{NotifInvalidInput, "unknown action: " + action})
		return
	}

	sess := s.sessions.FromRequest(r)

	// CSRF: X-SM-Token header or XToken param (all actions except Logout)
	if action != "Logout" && action != "Ping" && action != "Version" {
		tok := r.Header.Get("X-SM-Token")
		if tok == "" {
			if t, ok := params["XToken"].(string); ok {
				tok = t
			}
		}
		if sess == nil || sess.Token == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(sess.Token)) != 1 {
			s.writeEnvelope(w, action, nil, &APIError{NotifInvalidToken, "Invalid token"})
			return
		}
	}

	ctx := &Ctx{W: w, R: r, S: s, P: params, Sess: sess}
	if sess != nil && sess.Email != "" {
		acc, accErr := s.AccountFor(sess)
		if accErr != nil {
			ae, ok := accErr.(*APIError)
			if !ok {
				ae = &APIError{NotifUnknownError, accErr.Error()}
			}
			s.writeEnvelope(w, action, nil, ae)
			return
		}
		ctx.Acc = acc
	}

	res, err := fn(ctx)
	log.Printf("act=%s err=%v", action, err)
	if err != nil {
		if ae, ok := err.(*APIError); ok {
			s.writeEnvelope(w, action, nil, ae)
		} else {
			s.writeEnvelope(w, action, nil, &APIError{NotifUnknownError, err.Error()})
		}
		return
	}
	s.writeEnvelope(w, action, res, nil)
}

// paramStr returns a string param (empty if absent).
func (c *Ctx) paramStr(names ...string) string {
	for _, n := range names {
		if v, ok := c.P[n]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return ""
}

// paramInt returns an int param.
func (c *Ctx) paramInt(name string, def int) int {
	v, ok := c.P[name]
	if !ok {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, err := atoi(t)
		if err == nil {
			return n
		}
	}
	return def
}

// paramUIDs parses the "uids" param (array or comma string) to []uint32.
func (c *Ctx) paramUIDs() []uint32 {
	var res []uint32
	switch t := c.P["uids"].(type) {
	case []any:
		for _, v := range t {
			if f, ok := v.(float64); ok {
				res = append(res, uint32(f))
			}
		}
	case string:
		for _, p := range strings.Split(t, ",") {
			if n, err := atoi(strings.TrimSpace(p)); err == nil {
				res = append(res, uint32(n))
			}
		}
	}
	return res
}
