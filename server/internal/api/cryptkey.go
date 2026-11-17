package api

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"smgo/internal/cryptx"
)

func sha1Hex(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

// mainCryptKey mirrors MainAccount::CryptKey(): the 20-byte per-user key sealed
// in <userdir>/.cryptkey. The seal is created on first use, keyed by the IMAP
// password (or the email when security/insecure_cryptkey is On). A seal that
// cannot be opened with the current password yields notification 111
// (CryptKeyError) so the frontend can prompt for the old password
// (ResealCryptKey flow).
func (s *Server) mainCryptKey(mainDir, mainEmail, pass string) ([]byte, error) {
	salt := s.Cfg.Salt
	keyPass := pass
	if s.Cfg.Eng.GetBool("security", "insecure_cryptkey", false) {
		keyPass = mainEmail
	}
	path := filepath.Join(mainDir, ".cryptkey")
	b, err := os.ReadFile(path)
	if err != nil {
		inner := sha1Hex(pass + salt) // PHP: sha1(ImapPass() . APP_SALT) — hex string
		enc, encErr := cryptx.EncryptToJSON(inner, keyPass, salt)
		if encErr != nil {
			return nil, encErr
		}
		if mkErr := os.MkdirAll(mainDir, 0o700); mkErr == nil {
			_ = os.WriteFile(path, []byte(enc), 0o600)
		}
		k, _ := hex.DecodeString(inner)
		return k, nil
	}
	dec, ok := cryptx.DecryptFromJSON(strings.TrimSpace(string(b)), keyPass, salt, s.Cfg.EncryptCipher)
	if !ok {
		return nil, &APIError{NotifCryptKeyError, "Crypt key error"}
	}
	hexStr, _ := dec.(string)
	k, err := hex.DecodeString(hexStr)
	if err != nil || len(k) == 0 {
		return nil, &APIError{NotifCryptKeyError, "Crypt key error"}
	}
	return k, nil
}

// DoResealCryptKey — Actions\UserAuth::DoResealCryptKey: re-seal .cryptkey
// with the current password using the old password once (prompted by the
// frontend after error 111).
func (s *Server) DoResealCryptKey(c *Ctx) (any, error) {
	main := s.mainAccount(c.Sess)
	if main == nil {
		return nil, &APIError{NotifAuthError, "Access denied"}
	}
	oldPass := c.paramStr("passphrase")
	path := filepath.Join(main.StoreDir, ".cryptkey")
	b, err := os.ReadFile(path)
	if err != nil {
		return false, nil
	}
	inner, ok := cryptx.DecryptFromJSON(strings.TrimSpace(string(b)), oldPass, s.Cfg.Salt, s.Cfg.EncryptCipher)
	if !ok {
		return nil, &APIError{NotifCryptKeyError, "Crypt key error"}
	}
	hexStr, _ := inner.(string)
	if hexStr == "" {
		return nil, &APIError{NotifCryptKeyError, "Crypt key error"}
	}
	keyPass := main.Password
	if s.Cfg.Eng.GetBool("security", "insecure_cryptkey", false) {
		keyPass = main.Email
	}
	enc, err := cryptx.EncryptToJSON(hexStr, keyPass, s.Cfg.Salt)
	if err != nil {
		return false, nil
	}
	if err := os.WriteFile(path, []byte(enc), 0o600); err != nil {
		return false, nil
	}
	return true, nil
}
