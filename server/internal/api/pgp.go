package api

// PGP actions — RainLoop\Actions\Pgp trait parity (12 of 13; GnupgGenerateKey
// is not called by the 3.0.1 frontend). Crypto happens in the browser via
// OpenPGP.js; the server stores keys (.pgp dir, cryptkey-sealed private
// parts), proxies HKP keyserver lookups and drives the gpg binary (GnuPG).

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"smgo/internal/cryptx"
	"smgo/internal/gpgx"
)

// ---------------------------------------------------------------- storage

// pgpDir mirrors StorageType::PGP → <main user dir>/.pgp (never local).
func (s *Server) pgpDir(main *Account) string {
	return filepath.Join(main.StoreDir, ".pgp") + string(os.PathSeparator)
}

func (s *Server) pgpCryptKey(main *Account) ([]byte, error) {
	return s.mainCryptKey(main.StoreDir, main.Email, main.Password)
}

func hmacSHA1Hex(key []byte, data string) string {
	m := hmac.New(sha1.New, key)
	m.Write([]byte(data))
	return hex.EncodeToString(m.Sum(nil))
}

// backupPGPKey mirrors SnappyMail\PGP\Backup::PGPKey.
func (s *Server) backupPGPKey(main *Account, key, keyID string, doDelete bool) bool {
	id := keyID
	if id != "" {
		id = "0x" + id
	} else {
		id = sha1Hex(key)
	}
	dir := s.pgpDir(main)
	switch {
	case strings.Contains(key, "PGP PRIVATE KEY"):
		file := filepath.Join(dir, id+".key")
		if doDelete {
			if _, err := os.Stat(file); err != nil {
				return true
			}
			return os.Remove(file) == nil
		}
		hash, err := s.pgpCryptKey(main)
		if err != nil {
			return false
		}
		algo, iv, ct, err := cryptx.EncryptParts(key, string(hash), s.Cfg.Salt)
		if err != nil {
			return false
		}
		b64iv := base64.StdEncoding.EncodeToString(iv)
		b64ct := base64.StdEncoding.EncodeToString(ct)
		mac := hmacSHA1Hex(hash, b64ct)
		b, _ := json.Marshal([]string{algo, b64iv, b64ct, mac})
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return false
		}
		return os.WriteFile(file, b, 0o600) == nil
	case strings.Contains(key, "PGP PUBLIC KEY"):
		file := filepath.Join(dir, id+"_public.asc")
		if doDelete {
			if _, err := os.Stat(file); err != nil {
				return true
			}
			return os.Remove(file) == nil
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return false
		}
		return os.WriteFile(file, []byte(key), 0o600) == nil
	}
	return false
}

type pgpStoredKey struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// backupGetKeys mirrors Backup::getKeys.
func (s *Server) backupGetKeys(main *Account) (map[string][]pgpStoredKey, error) {
	res := map[string][]pgpStoredKey{"public": {}, "private": {}}
	dir := s.pgpDir(main)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return res, nil // PHP glob() on missing dir → empty
	}
	var hash []byte
	hashErr := false
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		file := filepath.Join(dir, name)
		if strings.HasSuffix(name, "_public.asc") {
			b, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			res["public"] = append(res["public"], pgpStoredKey{ID: name, Value: string(b)})
		} else if strings.HasSuffix(name, ".key") {
			if hashErr {
				continue
			}
			if hash == nil {
				h, err := s.pgpCryptKey(main)
				if err != nil {
					return res, err
				}
				hash = h
			}
			b, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			var parts []string
			if json.Unmarshal(b, &parts) != nil || len(parts) < 4 {
				continue
			}
			mac := parts[3]
			if parts[2] == "" || hmacSHA1Hex(hash, parts[2]) != mac {
				continue
			}
			iv, err1 := base64.StdEncoding.DecodeString(parts[1])
			ct, err2 := base64.StdEncoding.DecodeString(parts[2])
			if err1 != nil || err2 != nil {
				continue
			}
			dec, ok := cryptx.DecryptParts(parts[0], iv, ct, string(hash), s.Cfg.Salt, s.Cfg.EncryptCipher)
			if !ok {
				continue
			}
			val, _ := dec.(string)
			if val == "" {
				continue
			}
			res["private"] = append(res["private"], pgpStoredKey{ID: name, Value: val})
		}
	}
	return res, nil
}

// ---------------------------------------------------------------- keyservers

// hkpFetch mirrors SnappyMail\PGP\Keyservers::fetch/get against the
// configured HKP host (keys.openpgp.org).
func hkpFetch(op, search string, fingerprint, exact bool) (string, error) {
	u := fmt.Sprintf("https://keys.openpgp.org/pks/lookup?op=%s&options=mr", op)
	if fingerprint {
		u += "&fingerprint=on"
	}
	if exact {
		u += "&exact=on"
	}
	u += "&search=" + url.QueryEscape(search)
	cl := &http.Client{Timeout: 15 * time.Second}
	resp, err := cl.Get(u)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("%d for %s key %s on keys.openpgp.org", resp.StatusCode, op, search)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 20*1024*1024))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

var reEmailInText = regexp.MustCompile(`[^\s<>]+@[^\s<>]+`)

type hkpIndexKey struct {
	Keyid          string           `json:"keyid"`
	Host           string           `json:"host"`
	Algo           int              `json:"algo"`
	Keylen         int              `json:"keylen"`
	Creationdate   *int64           `json:"creationdate"`
	Expirationdate *int64           `json:"expirationdate"`
	Uids           []map[string]any `json:"uids"`
}

// hkpIndex mirrors Keyservers::index (HKP colon format).
func hkpIndex(search string) ([]hkpIndexKey, error) {
	body, err := hkpFetch("index", search, true, false)
	if err != nil {
		return nil, err
	}
	var keys []hkpIndexKey
	var cur *hkpIndexKey
	now := time.Now().Unix()
	atoi := func(s string) int {
		n := 0
		for _, c := range s {
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + int(c-'0')
		}
		return n
	}
	optInt := func(s string) *int64 {
		if s == "" {
			return nil
		}
		v := int64(atoi(s))
		return &v
	}
	flush := func() {
		if cur != nil {
			keys = append(keys, *cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(body, "\n") {
		t := strings.Split(line, ":")
		switch t[0] {
		case "pub":
			flush()
			if len(t) != 7 {
				continue
			}
			if t[6] != "" || (t[5] != "" && atoi(t[5]) <= int(now)) {
				continue
			}
			cur = &hkpIndexKey{
				Keyid:          t[1],
				Host:           "https://keys.openpgp.org",
				Algo:           atoi(t[2]),
				Keylen:         atoi(t[3]),
				Creationdate:   optInt(t[4]),
				Expirationdate: optInt(t[5]),
				Uids:           []map[string]any{},
			}
		case "uid":
			if cur == nil {
				continue
			}
			if len(t) != 5 {
				continue
			}
			if t[4] != "" || (t[3] != "" && atoi(t[3]) <= int(now)) {
				continue
			}
			uid, err := url.QueryUnescape(t[1])
			if err != nil {
				uid = t[1]
			}
			cur.Uids = append(cur.Uids, map[string]any{
				"uid":            uid,
				"creationdate":   optInt(t[2]),
				"expirationdate": optInt(t[3]),
			})
		}
	}
	flush()
	return keys, nil
}

// ---------------------------------------------------------------- helpers

// pgpMain resolves the MAIN account (PHP getMainAccountFromToken — PGP
// storage and the GnuPG homedir always live under the main account).
func (s *Server) pgpMain(c *Ctx) *Account {
	if c.Sess == nil || c.Sess.Email == "" {
		return nil
	}
	return s.mainAccount(c.Sess)
}

// gpgFor returns the GnuPG instance for the main account or nil when the
// feature is disabled / no gpg binary exists (PHP GnuPG() returning null).
func (s *Server) gpgFor(main *Account) (*gpgx.GPG, error) {
	if main == nil || !s.Cfg.Gnupg {
		return nil, nil
	}
	return gpgx.New(filepath.Join(main.StoreDir, ".gnupg"))
}

// ---------------------------------------------------------------- actions

// DoGetPGPKeys — DoGetPGPKeys: all stored armored keys (backup + GnuPG
// public exports), deduped, for import into browser OpenPGP.js.
func (s *Server) DoGetPGPKeys(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	if main == nil {
		return []string{}, nil
	}
	values := []string{}
	seen := map[string]bool{}
	add := func(v string) {
		if v != "" && !seen[v] {
			seen[v] = true
			values = append(values, v)
		}
	}
	keys, err := s.backupGetKeys(main)
	if err != nil {
		return nil, err
	}
	for _, k := range keys["public"] {
		add(k.Value)
	}
	for _, k := range keys["private"] {
		add(k.Value)
	}
	if g, err := s.gpgFor(main); err == nil && g != nil {
		if info, err := g.AllKeysInfo(); err == nil {
			pub, _ := info["public"].([]any)
			for _, e := range pub {
				k, _ := e.(map[string]any)
				subs, _ := k["subkeys"].([]gpgx.Subkey)
				if len(subs) == 0 {
					continue
				}
				fpr, _ := subs[0]["fingerprint"].(string)
				if fpr == "" {
					fpr, _ = subs[0]["keyid"].(string)
				}
				if arm, err := g.Export(fpr, "", false); err == nil {
					add(arm)
				}
			}
		}
	}
	return values, nil
}

// DoPgpSearchKey — DoPgpSearchKey: fetch armored key text from the keyserver.
func (s *Server) DoPgpSearchKey(c *Ctx) (any, error) {
	body, err := hkpFetch("get", c.paramStr("query"), false, false)
	if err != nil {
		return nil, &APIError{NotifUnknownError, "Could not obtain public key from the keyservers."}
	}
	if body == "" {
		return false, nil
	}
	return body, nil
}

// DoPgpImportKey — DoPgpImportKey: import a key into the server backup
// storage and/or the GnuPG keyring; can fetch by keyId/email from HKP.
func (s *Server) DoPgpImportKey(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	if main == nil {
		return false, nil
	}
	key := c.paramStr("key")
	keyID := c.paramStr("keyId")
	email := c.paramStr("email")
	if key == "" {
		if keyID == "" {
			if m := reEmailInText.FindString(email); m != "" {
				email = m
			}
			if email != "" {
				if idx, err := hkpIndex(email); err == nil && len(idx) > 0 {
					keyID = idx[0].Keyid
				}
			}
		}
		if keyID != "" {
			if body, err := hkpFetch("get", keyID, false, false); err == nil {
				key = body
			}
		}
	}
	result := map[string]any{}
	if key != "" {
		key = strings.TrimSpace(key)
		result["backup"] = paramBool(c.P, "backup") && s.backupPGPKey(main, key, "", false)
		gnuOK := false
		if paramBool(c.P, "gnuPG") {
			if g, err := s.gpgFor(main); err == nil && g != nil {
				if imp, err := g.Import(key); err == nil {
					gnuOK = imp != nil
				}
			}
		}
		result["gnuPG"] = paramBool(c.P, "gnuPG") && gnuOK
	}
	return result, nil
}

// DoPgpStoreKeyPair — DoPgpStoreKeyPair: store a generated keypair;
// onServer/inGnuPG are bitmasks (1 = public, 2 = private).
func (s *Server) DoPgpStoreKeyPair(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	if main == nil {
		return false, nil
	}
	pub := c.paramStr("publicKey")
	priv := c.paramStr("privateKey")
	result := map[string]any{
		"onServer": []any{false, false},
		"inGnuPG":  []any{false, false},
	}
	onServer := c.paramInt("onServer", 0)
	on, _ := result["onServer"].([]any)
	if pub != "" && onServer&1 != 0 {
		on[0] = s.backupPGPKey(main, pub, "", false)
	}
	if priv != "" && onServer&2 != 0 {
		on[1] = s.backupPGPKey(main, priv, "", false)
	}
	inGnuPG := c.paramInt("inGnuPG", 0)
	if inGnuPG != 0 {
		g, err := s.gpgFor(main)
		if err != nil {
			return nil, &APIError{NotifUnknownError, err.Error()}
		}
		ing, _ := result["inGnuPG"].([]any)
		if g != nil {
			if pub != "" && inGnuPG&1 != 0 {
				imp, err := g.Import(pub)
				ing[0] = err == nil && imp != nil
			}
			if priv != "" && inGnuPG&2 != 0 {
				imp, err := g.Import(priv)
				ing[1] = err == nil && imp != nil
			}
		}
	}
	return result, nil
}

// DoGetStoredPGPKeys — DoGetStoredPGPKeys: raw backup keyring listing.
func (s *Server) DoGetStoredPGPKeys(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	if main == nil {
		return map[string][]pgpStoredKey{"public": {}, "private": {}}, nil
	}
	keys, err := s.backupGetKeys(main)
	if err != nil {
		return nil, err
	}
	return keys, nil
}

// DoStorePGPKey — DoStorePGPKey: store one armored key under an explicit id.
func (s *Server) DoStorePGPKey(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	key := c.paramStr("key")
	keyID := c.paramStr("keyId")
	if main == nil || key == "" || keyID == "" {
		return false, nil
	}
	return s.backupPGPKey(main, key, keyID, false), nil
}

// DoDeletePGPKey — DoDeletePGPKey: remove a stored key; envelope code =
// int(!success).
func (s *Server) DoDeletePGPKey(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	key := c.paramStr("key")
	success := false
	if main != nil && key != "" {
		success = s.backupPGPKey(main, key, c.paramStr("keyId"), true)
	}
	code := 0
	if !success {
		code = 1
	}
	return resultWithExtras{Result: success, Extras: map[string]any{"code": code}}, nil
}

// DoGnupgGetKeys — DoGnupgGetKeys: gpg keyring listing (public/private).
func (s *Server) DoGnupgGetKeys(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	g, err := s.gpgFor(main)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	if g == nil {
		return false, nil
	}
	info, err := g.AllKeysInfo()
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return info, nil
}

// DoGnupgDeleteKey — DoGnupgDeleteKey.
func (s *Server) DoGnupgDeleteKey(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	g, err := s.gpgFor(main)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	if g == nil {
		return false, nil
	}
	if err := g.DeleteKey(c.paramStr("keyId"), paramBool(c.P, "isPrivate")); err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return true, nil
}

// DoGnupgExportKey — DoGnupgExportKey: armored export (private needs the
// passphrase, loopback pinentry).
func (s *Server) DoGnupgExportKey(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	g, err := s.gpgFor(main)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	if g == nil {
		return false, nil
	}
	isPriv := paramBool(c.P, "isPrivate")
	arm, err := g.Export(c.paramStr("keyId"), c.paramStr("passphrase"), isPriv)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return arm, nil
}

// DoGnupgDecrypt — DoGnupgDecrypt: decrypt an armored part (fetched from IMAP
// when data is empty) with the given key passphrase.
func (s *Server) DoGnupgDecrypt(c *Ctx) (any, error) {
	main := s.pgpMain(c)
	g, err := s.gpgFor(main)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	if g == nil {
		return false, nil
	}
	pass := c.paramStr("passphrase")
	data := c.paramStr("data")
	if data != "" {
		out, err := g.Decrypt([]byte(data), pass)
		if err != nil {
			return nil, &APIError{NotifUnknownError, err.Error()}
		}
		return out, nil
	}
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	uid := uint32(c.paramInt("uid", 0))
	partID := c.paramStr("partId")
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, &APIError{NotifMailServerError, err.Error()}
	}
	defer cl.Close()
	// PHP MessageMimeStream: fetch part MIME headers, decode CTE, feed gpg
	mimeHdr, err := cl.FetchPeekPart(folder, uid, partID, true)
	if err != nil {
		return nil, &APIError{NotifCantGetMessage, err.Error()}
	}
	raw, err := cl.FetchPeekPart(folder, uid, partID, false)
	if err != nil {
		return nil, &APIError{NotifCantGetMessage, err.Error()}
	}
	cte := headerValue(string(mimeHdr), "Content-Transfer-Encoding")
	out, err := g.Decrypt(decodeCTE(raw, cte), pass)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return map[string]any{"data": out, "signatures": []any{}}, nil
}

// headerValue returns the first value of a header in a raw header block
// (folded continuation lines joined, case-insensitive name).
func headerValue(hdr, name string) string {
	var out *string
	var acc []string
	for _, l := range strings.Split(strings.ReplaceAll(hdr, "\r\n", "\n"), "\n") {
		if l == "" {
			break // end of header block
		}
		if (l[0] == ' ' || l[0] == '	') && out != nil {
			*out += " " + strings.TrimSpace(l)
			continue
		}
		i := strings.Index(l, ":")
		if i < 0 {
			continue
		}
		if out == nil && strings.EqualFold(l[:i], name) {
			acc = append(acc, strings.TrimSpace(l[i+1:]))
			out = &acc[len(acc)-1]
		}
	}
	if out == nil {
		return ""
	}
	return *out
}

var reCRLF = regexp.MustCompile(`\r?\n`)
var reNonASCII = regexp.MustCompile(`[^\x00-\x7F]`)

var sigSummary = []struct {
	bit    int
	text   string
}{
	{1, "The signature is fully valid."},
	{2, "The signature is good but one might want to display some extra information. Check the other bits."},
	{4, "The signature is bad. It might be useful to check other bits and display more information, i.e. a revoked certificate might not render a invalid when the message was received prior to the cause for the revocation."},
	{8, "The key or at least one certificate has been revoked."},
	{16, "The key or one of the certificates has expired. It is probably a good idea to display the date of the expiration."},
	{32, "The signature has expired."},
	{64, "Can’t verify due to a missing key or certificate."},
	{128, "The CRL (or an equivalent mechanism) is not available."},
	{256, "Available CRL is too old."},
	{512, "A policy requirement was not met."},
	{1024, "A system error occurred."},
}

func summaryMessage(summary int) string {
	var parts []string
	for _, s := range sigSummary {
		if summary&s.bit != 0 {
			parts = append(parts, s.text)
		}
	}
	return strings.Join(parts, "\n")
}

// DoPgpVerifyMessage — DoPgpVerifyMessage (RFC 3156 §5): verify a signed
// message via GnuPG.
func (s *Server) DoPgpVerifyMessage(c *Ctx) (any, error) {
	var text, sig string
	bodyPart := c.paramStr("bodyPart")
	if bodyPart != "" {
		text = reCRLF.ReplaceAllString(bodyPart, "\r\n")
		sig = c.paramStr("sigPart")
	} else {
		acc, err := c.requireAccount()
		if err != nil {
			return nil, err
		}
		folder := c.paramStr("folder")
		uid := uint32(c.paramInt("uid", 0))
		partID := c.paramStr("partId")
		sigPartID := c.paramStr("sigPartId")
		cl, _, err := s.dialAccount(acc)
		if err != nil {
			return nil, &APIError{NotifMailServerError, err.Error()}
		}
		defer cl.Close()
		body, err := cl.FetchPeekPart(folder, uid, partID, false)
		if err != nil {
			return nil, &APIError{NotifCantGetMessage, err.Error()}
		}
		mimeHdr, err := cl.FetchPeekPart(folder, uid, partID, true)
		if err != nil {
			return nil, &APIError{NotifCantGetMessage, err.Error()}
		}
		if sigPartID != "" {
			sigBody, err := cl.FetchPeekPart(folder, uid, sigPartID, false)
			if err != nil {
				return nil, &APIError{NotifCantGetMessage, err.Error()}
			}
			text = reCRLF.ReplaceAllString(string(mimeHdr)+string(body), "\r\n")
			sig = reNonASCII.ReplaceAllString(string(sigBody), "")
		} else {
			// clearsigned text
			text = string(body)
			sig = ""
			cte := headerValue(string(mimeHdr), "Content-Transfer-Encoding")
			if strings.EqualFold(strings.TrimSpace(cte), "base64") ||
				strings.EqualFold(strings.TrimSpace(cte), "quoted-printable") {
				text = string(decodeCTE(body, cte))
			}
		}
	}

	// tryGnuPG defaults to 1 (OpenPGP.js sets it to 0); PHP !empty semantics
	tryGnuPG := true
	if _, ok := c.P["tryGnuPG"]; ok {
		tryGnuPG = paramBool(c.P, "tryGnuPG")
	}
	if tryGnuPG {
		main := s.pgpMain(c)
		g, err := s.gpgFor(main)
		if err != nil {
			return nil, &APIError{NotifUnknownError, err.Error()}
		}
		if g == nil {
			return false, nil
		}
		sigs, err := g.Verify(text, sig)
		if err != nil {
			return nil, &APIError{NotifUnknownError, err.Error()}
		}
		if len(sigs) == 0 {
			return false, nil
		}
		info := sigs[0]
		sum, _ := info["summary"].(int)
		status, _ := info["status"].(int)
		validity, _ := info["validity"].(int)
		fpr, _ := info["fingerprint"].(string)
		return map[string]any{
			"fingerprint": fpr,
			"validity":    validity,
			"status":      status,
			"summary":     sum,
			"message":     summaryMessage(sum),
		}, nil
	}
	return map[string]any{"text": text, "signature": sig}, nil
}
