package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"smgo/internal/cryptx"
	"smgo/internal/imapx"
)

// Additional (multi-)accounts — RainLoop Actions\Accounts trait +
// Model\AdditionalAccount. Storage: <main user dir>/additionalaccounts, a JSON
// object keyed by email; the password is sealed with the main account cryptkey
// (Crypt::EncryptUrlSafe) and HMAC'd (sha1).

// resultWithExtras lets an action add top-level envelope fields
// (PHP TrueResponse($aAdditionalParams) merge, e.g. AccountDelete's Reload).
type resultWithExtras struct {
	Result any
	Extras map[string]any
}

// secureFileName mirrors MailSo\Base\Utils::SecureFileName.
// GHSA-m3v9-gh63-3jc8 backport (upstream 3.3.1): injective "#<hex>-" encoding
// of replaced runs — "alice+tag" and "alice-tag" no longer share a directory.
var (
	secureCtrlReAPI = regexp.MustCompile(`[\pC]+`)
	secureRunReAPI  = regexp.MustCompile(`[|\\?*<":>+[\]/&]+`)
)

func secureFileName(s string) string {
	s = secureCtrlReAPI.ReplaceAllString(s, "")
	return secureRunReAPI.ReplaceAllStringFunc(s, func(m string) string {
		return "#" + hex.EncodeToString([]byte(m)) + "-"
	})
}

func (s *Server) additionalAccountsPath(mainDir string) string {
	return filepath.Join(mainDir, "additionalaccounts")
}

// loadAdditionalAccounts reads the storage map (unordered).
func (s *Server) loadAdditionalAccounts(mainDir string) map[string]map[string]any {
	m := map[string]map[string]any{}
	b, err := os.ReadFile(s.additionalAccountsPath(mainDir))
	if err != nil {
		return m
	}
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]map[string]any{}
	}
	return m
}

// additionalAccountsOrdered returns keys in file order (PHP json_decode keeps
// insertion order; the frontend persists a user-defined sort there).
func (s *Server) additionalAccountsOrdered(mainDir string) ([]string, map[string]map[string]any) {
	m := s.loadAdditionalAccounts(mainDir)
	var order []string
	b, err := os.ReadFile(s.additionalAccountsPath(mainDir))
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(b))
		tok, err := dec.Token()
		if err == nil {
			if d, ok := tok.(json.Delim); ok && d == '{' {
				for dec.More() {
					kt, err := dec.Token()
					if err != nil {
						break
					}
					key, _ := kt.(string)
					var v json.RawMessage
					if dec.Decode(&v) != nil {
						break
					}
					if _, ok := m[key]; ok {
						order = append(order, key)
					}
				}
			}
		}
	}
	return order, m
}

func (s *Server) saveAdditionalAccounts(mainDir string, m map[string]map[string]any) error {
	path := s.additionalAccountsPath(mainDir)
	if len(m) == 0 {
		os.Remove(path) // PHP StorageProvider()->Clear
		return nil
	}
	if err := os.MkdirAll(mainDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func entryStr(entry map[string]any, key string) string {
	v, _ := entry[key].(string)
	return v
}

func entrySmtpUser(entry map[string]any) string {
	if smtp, ok := entry["smtp"].(map[string]any); ok {
		v, _ := smtp["user"].(string)
		return v
	}
	return ""
}

func hmacSha1Hex(key []byte, data string) string {
	h := hmac.New(sha1.New, key)
	h.Write([]byte(data))
	return hex.EncodeToString(h.Sum(nil))
}

// resolveAdditional builds an Account for an additional account entry
// (AdditionalAccount::NewInstanceFromTokenArray).
func (s *Server) resolveAdditional(main *Account, email string) (*Account, error) {
	if email == "" {
		return nil, &APIError{NotifAccountDoesNotExist, "Account does not exist"}
	}
	m := s.loadAdditionalAccounts(main.StoreDir)
	entry, ok := m[email]
	if !ok || entry == nil {
		return nil, &APIError{NotifAccountDoesNotExist, "Account does not exist"}
	}
	key, err := s.mainCryptKey(main.StoreDir, main.Email, main.Password)
	if err != nil {
		return nil, err
	}
	pass := entryStr(entry, "pass")
	if h := entryStr(entry, "hmac"); h != "" {
		if h == hmacSha1Hex(key, pass) {
			if dec, ok := cryptx.DecryptUrlSafe(pass, string(key), s.Cfg.Salt, s.Cfg.EncryptCipher); ok {
				pass, _ = dec.(string)
			} else {
				pass = ""
			}
		} else {
			pass = ""
		}
	}
	if pass == "" || entryStr(entry, "login") == "" {
		return nil, &APIError{NotifAccountSwitchFailed, "Account switch failed"}
	}
	at := strings.Index(email, "@")
	domain := ""
	if at > 0 {
		domain = email[at+1:]
	}
	acc := &Account{
		Email:        email,
		Login:        localPart(email),
		Name:         entryStr(entry, "name"),
		Password:     pass,
		Domain:       domain,
		Session:      main.Session,
		ImapLogin:    entryStr(entry, "login"),
		SmtpLogin:    entrySmtpUser(entry),
		IsAdditional: true,
		MainEmail:    main.Email,
		StoreDir:     main.StoreDir,
		LocalDir:     filepath.Join(main.StoreDir, secureFileName(email)),
	}
	// AdditionalAccount::Hash = sha1(Account::Hash . ParentEmail)
	acc.Hash = sha1Hex(accHashRaw(email, acc.ImapLogin, s.Cfg.Salt) + main.Email)
	return acc, nil
}

// DoAccountSetup — add/edit an additional account (Actions\Accounts::DoAccountSetup).
// Accepts JSON or FormData (the popup submits FormData: email, password, name, new).
func (s *Server) DoAccountSetup(c *Ctx) (any, error) {
	if !s.Cfg.AllowAdditionalAcc {
		return false, nil
	}
	main := s.mainAccount(c.Sess)
	if main == nil {
		return nil, &APIError{NotifAuthError, "Access denied"}
	}
	email := strings.TrimSpace(c.paramStr("email"))
	pass := c.paramStr("password")
	bNew := true // PHP: !empty(GetActionParam('new', 1))
	if _, ok := c.P["new"]; ok {
		bNew = paramBool(c.P, "new")
	}

	m := s.loadAdditionalAccounts(main.StoreDir)
	var entry map[string]any

	if bNew || pass != "" {
		// LoginProcess(email, pass, false): resolve domain + test IMAP login.
		if !strings.Contains(email, "@") || pass == "" {
			return nil, &APIError{NotifInvalidInput, "Invalid input argument"}
		}
		dom := s.Domains.Resolve(email)
		if dom == nil {
			return nil, &APIError{NotifDomainNotAllowed, "Domain not allowed"}
		}
		imapConn := s.applyHostOverride(dom.IMAP)
		imapLogin := imapLoginName(email, imapConn)
		cl, err := imapx.Dial(imapConn, imapLogin, pass, s.Cfg.VerifyCertificate)
		if err != nil {
			return nil, &APIError{NotifConnectionError, "Cannot connect to IMAP server: " + err.Error()}
		}
		cl.Close()
		smtpLogin := imapLoginName(email, s.smtpConn(dom))

		key, err := s.mainCryptKey(main.StoreDir, main.Email, main.Password)
		if err != nil {
			return nil, err
		}
		enc, err := cryptx.EncryptUrlSafe(pass, string(key), s.Cfg.Salt)
		if err != nil {
			return nil, err
		}
		entry = map[string]any{
			"email": email,
			"login": imapLogin,
			"pass":  enc,
			"name":  "",
			"smtp":  map[string]any{"user": smtpLogin},
			"hmac":  hmacSha1Hex(key, enc),
		}
	} else {
		var ok bool
		entry, ok = m[email]
		if !ok || entry == nil {
			return nil, &APIError{NotifAccountDoesNotExist, "Account does not exist"}
		}
	}

	if bNew {
		if email == main.Email {
			return nil, &APIError{NotifAccountExists, "Account already exists"}
		}
		if _, exists := m[email]; exists {
			return nil, &APIError{NotifAccountExists, "Account already exists"}
		}
	} else if _, exists := m[email]; !exists {
		return nil, &APIError{NotifAccountDoesNotExist, "Account does not exist"}
	}

	entry["name"] = strings.TrimSpace(c.paramStr("name"))
	m[email] = entry
	if err := s.saveAdditionalAccounts(main.StoreDir, m); err != nil {
		return false, nil
	}
	return true, nil
}

// DoAccountSwitch — switch the session's current account
// (Actions\Accounts::DoAccountSwitch + UserAuth::switchAccount).
func (s *Server) DoAccountSwitch(c *Ctx) (any, error) {
	if !s.Cfg.AllowAdditionalAcc || c.Sess == nil {
		return false, nil
	}
	main := s.mainAccount(c.Sess)
	if main == nil {
		return false, nil
	}
	email := strings.TrimSpace(c.paramStr("Email"))
	if email == "" {
		return false, nil
	}
	if email == main.Email {
		c.Sess.Current = ""
		return s.accountData(main), nil
	}
	acc, err := s.resolveAdditional(main, email)
	if err != nil {
		return nil, err
	}
	// Test the login before committing the switch.
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, &APIError{NotifAccountSwitchFailed, "Account switch failed"}
	}
	cl.Close()
	c.Sess.Current = acc.Email
	return s.accountData(acc), nil
}

// DoAccountDelete — remove an additional account (Actions\Accounts::DoAccountDelete).
func (s *Server) DoAccountDelete(c *Ctx) (any, error) {
	if !s.Cfg.AllowAdditionalAcc || c.Sess == nil {
		return false, nil
	}
	main := s.mainAccount(c.Sess)
	if main == nil {
		return false, nil
	}
	email := strings.TrimSpace(c.paramStr("emailToDelete"))
	m := s.loadAdditionalAccounts(main.StoreDir)
	if email == "" || m[email] == nil {
		return false, nil
	}
	reload := c.Sess.Current == email
	if reload {
		c.Sess.Current = "" // PHP: Cookies::clear(AUTH_ADDITIONAL_TOKEN_KEY)
	}
	delete(m, email)
	if err := s.saveAdditionalAccounts(main.StoreDir, m); err != nil {
		return false, nil
	}
	return resultWithExtras{Result: true, Extras: map[string]any{"Reload": reload}}, nil
}

// DoAccountUnread — INBOX unseen count of an additional account
// (Actions\Accounts::DoAccountUnread).
func (s *Server) DoAccountUnread(c *Ctx) (any, error) {
	main := s.mainAccount(c.Sess)
	if main == nil {
		return nil, &APIError{NotifAuthError, "Access denied"}
	}
	acc, err := s.resolveAdditional(main, strings.TrimSpace(c.paramStr("email")))
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	st, err := cl.Status("INBOX")
	if err != nil {
		return nil, &APIError{NotifConnectionError, err.Error()}
	}
	return map[string]any{"unreadEmails": int(st.Unseen)}, nil
}

// accountData mirrors Actions\Accounts::getAccountData (merged into AppData
// and returned by DoAccountSwitch).
func (s *Server) accountData(acc *Account) map[string]any {
	cfg := s.Cfg
	minRefresh := max(5, cfg.MinRefreshInterval)
	interval := max(15, minRefresh)
	res := map[string]any{
		"Email":              acc.Email,
		"accountHash":        acc.Hash,
		"mainEmail":          acc.mainEmail(),
		"contactsAllowed":    s.contactsEnabled(),
		"HideUnsubscribed":   false,
		"defaultSort":        "",
		"useThreads":         cfg.Defaults["mail_use_threads"] == "On",
		"threadAlgorithm":    "",
		"ReplySameFolder":    false,
		"HideDeleted":        true,
		"ShowUnreadCount":    false,
		"UnhideKolabFolders": false,
		"CheckMailInterval":  interval,
	}
	sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
	res["SentFolder"] = str(sl, "SentFolder", "")
	res["DraftsFolder"] = str(sl, "DraftsFolder", "")
	res["JunkFolder"] = str(sl, "JunkFolder", "")
	res["TrashFolder"] = str(sl, "TrashFolder", "")
	res["ArchiveFolder"] = str(sl, "ArchiveFolder", "")
	res["HideUnsubscribed"] = boolean(sl, "HideUnsubscribed", false)
	res["defaultSort"] = str(sl, "defaultSort", "")
	res["useThreads"] = boolean(sl, "UseThreads", res["useThreads"].(bool))
	res["threadAlgorithm"] = str(sl, "threadAlgorithm", "")
	res["ReplySameFolder"] = boolean(sl, "ReplySameFolder", false)
	res["HideDeleted"] = boolean(sl, "HideDeleted", true)
	res["ShowUnreadCount"] = boolean(sl, "ShowUnreadCount", false)
	res["UnhideKolabFolders"] = boolean(sl, "UnhideKolabFolders", false)
	res["CheckMailInterval"] = max(num(sl, "CheckMailInterval", interval), minRefresh)
	return res
}
