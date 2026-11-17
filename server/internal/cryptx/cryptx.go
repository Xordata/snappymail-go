// Package cryptx implements SnappyMail Crypt compatibility
// (app/libraries/snappymail/crypt.php) so the Go port reads and writes the
// same .cryptkey seals and additionalaccounts password tokens as PHP.
//
// Token wire formats:
//   - urlsafe: "algo.urlsafe64(iv).urlsafe64(ciphertext)"
//   - JSON:    ["<std-b64 algo>","<std-b64 iv>","<std-b64 ct>"]
//
// Algorithms: "sodium" (XChaCha20-Poly1305, AAD=APP_SALT, key=pad(sha1(key+salt),32))
// is what modern PHP writes and what Go writes; "openssl" (cipher from
// security/encrypt_cipher) is supported for reading. "xxtea" is refused,
// exactly like PHP does when sodium/openssl are available.
package cryptx

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/crypto/chacha20poly1305"
)

func passphrase(key, salt string) []byte {
	h := sha1.Sum([]byte(key + salt))
	return h[:]
}

// padKey truncates or zero-pads like openssl_encrypt does with short keys.
func padKey(k []byte, n int) []byte {
	if len(k) >= n {
		return k[:n]
	}
	out := make([]byte, n)
	copy(out, k)
	return out
}

func urlB64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func urlB64Dec(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }

// encryptParts mirrors Crypt::Encrypt (sodium branch, always available in Go).
func encryptParts(data any, key, salt string) (algo string, iv, ct []byte, err error) {
	payload, err := json.Marshal(data)
	if err != nil {
		return "", nil, nil, err
	}
	a, err := chacha20poly1305.NewX(padKey(passphrase(key, salt), chacha20poly1305.KeySize))
	if err != nil {
		return "", nil, nil, err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", nil, nil, err
	}
	return "sodium", nonce, a.Seal(nil, nonce, payload, []byte(salt)), nil
}

func decryptParts(algo string, iv, ct []byte, key, salt, cipherName string) (any, bool) {
	var plain []byte
	switch strings.ToLower(algo) {
	case "sodium":
		a, err := chacha20poly1305.NewX(padKey(passphrase(key, salt), chacha20poly1305.KeySize))
		if err != nil {
			return nil, false
		}
		var err2 error
		plain, err2 = a.Open(nil, iv, ct, []byte(salt))
		if err2 != nil {
			return nil, false
		}
	case "openssl":
		var err error
		plain, err = opensslDecrypt(ct, iv, passphrase(key, salt), cipherName)
		if err != nil {
			return nil, false
		}
	default: // xxtea and anything else: refused (PHP parity)
		return nil, false
	}
	var out any
	if json.Unmarshal(plain, &out) != nil {
		return nil, false
	}
	return out, true
}

// opensslDecrypt decrypts a PHP openssl_encrypt(OPENSSL_RAW_DATA) payload.
// The cipher name comes from config security/encrypt_cipher; names Go's stdlib
// cannot run (e.g. aes-256-cbc-hmac-sha1, which PHP's setCipher also rejects
// and falls back from) resolve to aes-256-cbc like PHP's fallback chain.
func opensslDecrypt(ct, iv, key []byte, cipherName string) ([]byte, error) {
	name := strings.ToLower(strings.TrimSpace(cipherName))
	keySize := 16
	mode := "cfb8"
	switch name {
	case "aes-128-cfb8":
	case "aes-192-cfb8":
		keySize = 24
	case "aes-256-cfb8":
		keySize = 32
	case "aes-128-cbc":
		mode = "cbc"
	case "aes-192-cbc":
		mode, keySize = "cbc", 24
	case "aes-256-cbc":
		mode, keySize = "cbc", 32
	default:
		// PHP: unsupported configured cipher falls back to aes-256-cbc.
		mode, keySize = "cbc", 32
	}
	block, err := aes.NewCipher(padKey(key, keySize))
	if err != nil {
		return nil, err
	}
	if len(iv) != block.BlockSize() || len(ct) == 0 || len(ct)%block.BlockSize() != 0 && mode == "cbc" {
		return nil, errors.New("cryptx: bad iv/ct length")
	}
	switch mode {
	case "cfb8":
		return cfb8(block, iv, ct), nil
	default:
		if len(ct)%block.BlockSize() != 0 {
			return nil, errors.New("cryptx: bad ct length")
		}
		out := make([]byte, len(ct))
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, ct)
		return pkcs7Unpad(out, block.BlockSize())
	}
}

// cfb8 implements 8-bit CFB (openssl aes-*-cfb8), byte-at-a-time feedback.
func cfb8(block cipher.Block, iv, ct []byte) []byte {
	out := make([]byte, len(ct))
	fb := make([]byte, block.BlockSize())
	copy(fb, iv)
	var ks [16]byte
	for i, c := range ct {
		block.Encrypt(ks[:], fb)
		out[i] = c ^ ks[0]
		copy(fb, fb[1:])
		fb[len(fb)-1] = c
	}
	return out
}

func pkcs7Unpad(b []byte, blockSize int) ([]byte, error) {
	n := len(b)
	if n == 0 || n%blockSize != 0 {
		return nil, errors.New("cryptx: bad padding")
	}
	pad := int(b[n-1])
	if pad == 0 || pad > blockSize || pad > n {
		return nil, errors.New("cryptx: bad padding")
	}
	return b[:n-pad], nil
}

// EncryptUrlSafe mirrors Crypt::EncryptUrlSafe.
func EncryptUrlSafe(data any, key, salt string) (string, error) {
	algo, iv, ct, err := encryptParts(data, key, salt)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{urlB64([]byte(algo)), urlB64(iv), urlB64(ct)}, "."), nil
}

// DecryptUrlSafe mirrors Crypt::DecryptUrlSafe.
func DecryptUrlSafe(s, key, salt, cipherName string) (any, bool) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return nil, false
	}
	var raw [3][]byte
	for i, p := range parts {
		b, err := urlB64Dec(p)
		if err != nil || len(b) == 0 {
			return nil, false
		}
		raw[i] = b
	}
	return decryptParts(string(raw[0]), raw[1], raw[2], key, salt, cipherName)
}

// EncryptToJSON mirrors Crypt::EncryptToJSON (std base64 JSON array).
func EncryptToJSON(data any, key, salt string) (string, error) {
	algo, iv, ct, err := encryptParts(data, key, salt)
	if err != nil {
		return "", err
	}
	b, _ := json.Marshal([]string{
		base64.StdEncoding.EncodeToString([]byte(algo)),
		base64.StdEncoding.EncodeToString(iv),
		base64.StdEncoding.EncodeToString(ct),
	})
	return string(b), nil
}

// EncryptParts mirrors Crypt::Encrypt (raw parts, algo NOT base64'd —
// PGP backup files store [algo, b64(iv), b64(ct), hmac] per Backup::PGPKey).
func EncryptParts(data any, key, salt string) (algo string, iv, ct []byte, err error) {
	return encryptParts(data, key, salt)
}

// DecryptParts mirrors Crypt::Decrypt with already-decoded parts.
func DecryptParts(algo string, iv, ct []byte, key, salt, cipherName string) (any, bool) {
	return decryptParts(algo, iv, ct, key, salt, cipherName)
}

// DecryptFromJSON mirrors Crypt::DecryptFromJSON.
func DecryptFromJSON(s, key, salt, cipherName string) (any, bool) {
	var parts []string
	if json.Unmarshal([]byte(s), &parts) != nil || len(parts) != 3 {
		return nil, false
	}
	var raw [3][]byte
	for i, p := range parts {
		b, err := base64.StdEncoding.DecodeString(p)
		if err != nil || len(b) == 0 {
			return nil, false
		}
		raw[i] = b
	}
	return decryptParts(string(raw[0]), raw[1], raw[2], key, salt, cipherName)
}
