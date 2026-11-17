package api

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
)

// Sign-me ("remember me") — Go-native wire format (the cookie is opaque to the
// frontend): smremember = urlsafe_b64(AES-256-GCM(JSON{email,login,name,domain,
// password,uuid,secret})) keyed from APP_SALT. A revocation file
// storage/<domain>/<user>/.sign_me/<uuid> holds sha256(secret): deleting it
// kills the cookie server-side. PHP parity: 30-day lifetime refreshed on each
// auto-login; Logout does NOT clear it (PHP has the same TODO).

const signMeCookie = "smremember"

type signMeData struct {
	Email    string `json:"e"`
	Login    string `json:"l"`
	Name     string `json:"n"`
	Domain   string `json:"d"`
	Password string `json:"p"`
	UUID     string `json:"u"`
	Secret   string `json:"s"`
}

func (s *Server) signMeKey() []byte {
	sum := sha256.Sum256([]byte("smgo-signme:" + s.Cfg.Salt))
	return sum[:]
}

func (s *Server) signMeSeal(plain []byte) ([]byte, error) {
	bl, err := aes.NewCipher(s.signMeKey())
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(bl)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

func (s *Server) signMeOpen(sealed []byte) ([]byte, error) {
	bl, err := aes.NewCipher(s.signMeKey())
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(bl)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errNoAuth
	}
	return gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], nil)
}

func (s *Server) signMeFile(domain, user, uuid string) string {
	return filepath.Join(s.Cfg.UserDir(domain, user), ".sign_me", uuid)
}

// SetSignMeToken issues a fresh sign-me cookie + revocation file.
func (s *Server) SetSignMeToken(w http.ResponseWriter, r *http.Request, sess *Session) {
	d := &signMeData{
		Email: sess.Email, Login: sess.Login, Name: sess.Name,
		Domain: sess.Domain, Password: sess.Password,
		UUID: randHex(8), Secret: randHex(32),
	}
	plain, err := json.Marshal(d)
	if err != nil {
		return
	}
	sealed, err := s.signMeSeal(plain)
	if err != nil {
		return
	}
	path := s.signMeFile(d.Domain, d.Login, d.UUID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	sum := sha256.Sum256([]byte(d.Secret))
	if err := os.WriteFile(path, []byte(hex.EncodeToString(sum[:])), 0o600); err != nil {
		return
	}
	SetCookie(w, signMeCookie, base64.RawURLEncoding.EncodeToString(sealed),
		3600*24*30, s.Cfg.CookieSameSite, s.cookieSecure(r))
}

// trySignMe auto-creates a session from a valid smremember cookie (nil if none).
func (s *Server) trySignMe(w http.ResponseWriter, r *http.Request) *Session {
	ck, err := r.Cookie(signMeCookie)
	if err != nil || ck.Value == "" {
		return nil
	}
	sealed, err := base64.RawURLEncoding.DecodeString(ck.Value)
	if err != nil {
		return nil
	}
	plain, err := s.signMeOpen(sealed)
	if err != nil {
		return nil
	}
	var d signMeData
	if json.Unmarshal(plain, &d) != nil || d.Email == "" || d.UUID == "" {
		return nil
	}
	want, err := os.ReadFile(s.signMeFile(d.Domain, d.Login, d.UUID))
	if err != nil {
		return nil
	}
	sum := sha256.Sum256([]byte(d.Secret))
	if hex.EncodeToString(sum[:]) != string(trimBS(want)) {
		return nil
	}
	sess := s.ensureSession(w, r)
	sess.Email = d.Email
	sess.Domain = d.Domain
	sess.Login = d.Login
	sess.Name = d.Name
	sess.Password = d.Password
	// refresh lifetime like PHP GetAccountFromSignMeToken -> SetSignMeToken
	s.SetSignMeToken(w, r, sess)
	return sess
}

func trimBS(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}
