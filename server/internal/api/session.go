package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Session is server-side state bound to the smaccount cookie.
// Unlike PHP SnappyMail (which encrypts everything into the cookie),
// the Go port keeps an opaque session id in the cookie and state here.
// The frontend treats the cookie as opaque, so this is wire-compatible.
type Session struct {
	ID       string
	Token    string // CSRF token (System.token / X-SM-Token)
	Email    string
	Login    string
	Name     string
	Domain   string
	Password string // kept in memory only, like PHP keeps it in the sealed cookie
	// Current is the email of the switched AdditionalAccount ("" = main).
	// PHP keeps this in the encrypted smadditional cookie; the Go session id
	// is opaque to the frontend, so a session field is wire-equivalent.
	Current string
	Created time.Time
	Extra   map[string]any
}

// SessionStore is a concurrency-safe session map with GC.
type SessionStore struct {
	mu    sync.Mutex
	items map[string]*Session
}

func NewSessionStore() *SessionStore {
	s := &SessionStore{items: make(map[string]*Session)}
	go s.gcLoop()
	return s
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// New creates and stores a fresh session.
func (st *SessionStore) New() *Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := &Session{
		ID:      randHex(16),
		Token:   randHex(16),
		Created: time.Now(),
		Extra:   make(map[string]any),
	}
	st.items[s.ID] = s
	return s
}

// Get returns a session by id.
func (st *SessionStore) Get(id string) *Session {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.items[id]
}

// Delete removes a session.
func (st *SessionStore) Delete(id string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.items, id)
}

// FromRequest resolves the session from the smaccount cookie (nil if none/invalid).
func (st *SessionStore) FromRequest(r *http.Request) *Session {
	ck, err := r.Cookie("smaccount")
	if err != nil || ck.Value == "" || ck.Value == "0" {
		return nil
	}
	return st.Get(ck.Value)
}

// cookieSecure mirrors SnappyMail\Cookies::init: Secure when the request is
// HTTPS (directly or via a TLS-terminating proxy that sets X-Forwarded-Proto),
// when SameSite=None (browsers require Secure with None), or when
// labs/cookie_default_secure is on. Note: NOT security/force_https (that flag
// only forces the HTTPS redirect).
func (s *Server) cookieSecure(r *http.Request) bool {
	if r.TLS != nil || strings.EqualFold(s.Cfg.CookieSameSite, "None") ||
		strings.EqualFold(s.Cfg.Labs["cookie_default_secure"], "On") {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// SetCookie issues the smaccount cookie.
func SetCookie(w http.ResponseWriter, name, value string, maxAgeSec int, sameSite string, secure bool) {
	ck := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		MaxAge:   maxAgeSec,
	}
	switch sameSite {
	case "None":
		ck.SameSite = http.SameSiteNoneMode
	case "Strict":
		ck.SameSite = http.SameSiteStrictMode
	default:
		ck.SameSite = http.SameSiteLaxMode
	}
	http.SetCookie(w, ck)
}

func (st *SessionStore) gcLoop() {
	for range time.Tick(10 * time.Minute) {
		st.mu.Lock()
		for id, s := range st.items {
			if time.Since(s.Created) > 12*time.Hour {
				delete(st.items, id)
			}
		}
		st.mu.Unlock()
	}
}
