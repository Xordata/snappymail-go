package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"smgo/internal/imapx"
)

// identityModel mirrors RainLoop Model/Identity storage fields.
type identityModel struct {
	Id                    string `json:"Id"`
	Label                 string `json:"Label"`
	Email                 string `json:"Email"`
	Name                  string `json:"Name"`
	ReplyTo               string `json:"ReplyTo"`
	Bcc                   string `json:"Bcc"`
	Signature             string `json:"Signature"`
	SignatureInsertBefore bool   `json:"SignatureInsertBefore"`
	SentFolder            string `json:"sentFolder"`
	PgpEncrypt            bool   `json:"pgpEncrypt"`
	PgpSign               bool   `json:"pgpSign"`
	SmimeKey              string `json:"smimeKey"`
	SmimeCertificate      string `json:"smimeCertificate"`
	SmimeCertificateChain string `json:"smimeCertificateChain"`

	exists bool `json:"-"` // set for synthesized default identity when popup_identity is On
}

// identityJSON reproduces Identity::jsonSerialize().
func identityJSON(m *identityModel) map[string]any {
	exists := true
	if m.exists {
		exists = false
	}
	return map[string]any{
		"@Object":             "Object/Identity",
		"id":                  m.Id,
		"label":               m.Label,
		"email":               m.Email,
		"name":                m.Name,
		"replyTo":             m.ReplyTo,
		"bcc":                 m.Bcc,
		"signature":           m.Signature,
		"signatureInsertBefore": m.SignatureInsertBefore,
		"sentFolder":          m.SentFolder,
		"pgpEncrypt":          m.PgpEncrypt,
		"pgpSign":             m.PgpSign,
		"smimeKey":            m.SmimeKey,
		"smimeCertificate":    m.SmimeCertificate,
		"smimeCertificateChain": m.SmimeCertificateChain,
		"exists":              exists,
	}
}

// loadIdentities reads <dir>/identities (JSON object keyed by id).
func (s *Server) loadIdentitiesDir(dir string) []*identityModel {
	path := filepath.Join(dir, "identities")
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var raw map[string]*identityModel
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	var res []*identityModel
	for _, v := range raw {
		if v != nil && v.Email != "" {
			res = append(res, v)
		}
	}
	return res
}

// DoAccountsAndIdentities returns main account list + identities
// (Actions/Accounts.php::DoAccountsAndIdentities).
// Providers/Identities.php: if no account-identity (id=="") exists, synthesize
// a default one from the account; when multiple identities are disallowed,
// return only the primary.
func (s *Server) DoAccountsAndIdentities(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	// PHP: Accounts = additional accounts only (the frontend unshifts the main
	// account itself from appdata mainEmail).
	accounts := []any{}
	if s.Cfg.AllowAdditionalAcc {
		main := s.mainAccount(c.Sess)
		order, m := s.additionalAccountsOrdered(main.StoreDir)
		for _, email := range order {
			accounts = append(accounts, map[string]any{
				"email": email,
				"name":  entryStr(m[email], "name"),
			})
		}
	}

	ids := s.loadIdentitiesDir(acc.LocalDir)
	var primary *identityModel
	var rest []*identityModel
	for _, id := range ids {
		if id.Id == "" {
			if primary == nil {
				p := *id
				p.Email = acc.Email // IsAccountIdentities -> SetEmail(account)
				primary = &p
			}
		} else {
			rest = append(rest, id)
		}
	}
	if primary == nil {
		// new Identity('', email); exists = !popup_identity (default On -> false)
		primary = &identityModel{Email: acc.Email, exists: true}
	}

	identities := []any{}
	if s.Cfg.AllowAdditionalIdent {
		// order: primary first (PHP sorts by identities_order when present)
		identities = append(identities, identityJSON(primary))
		for _, id := range rest {
			identities = append(identities, identityJSON(id))
		}
	} else {
		identities = append(identities, identityJSON(primary))
	}
	return map[string]any{"Accounts": accounts, "Identities": identities}, nil
}

// DoAccountsAndIdentitiesSortOrder stores identities order in CONFIG 'identities_order'.
func (s *Server) DoAccountsAndIdentitiesSortOrder(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	ids, _ := c.P["Identities"].([]any)
	if ids == nil {
		ids = []any{}
	}
	b, _ := json.Marshal(map[string]any{"Identities": ids})
	dir := acc.LocalDir
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, nil
	}
	if err := os.WriteFile(filepath.Join(dir, "identities_order"), b, 0o600); err != nil {
		return false, nil
	}
	return true, nil
}

// paramBool mirrors PHP !empty() over JSON booleans and FormData string values.
func paramBool(m map[string]any, key string) bool {
	switch v := m[key].(type) {
	case bool:
		return v
	case string:
		return v != "" && v != "0" && v != "false"
	case float64:
		return v != 0
	}
	return false
}

// loadIdentitiesMap reads <dir>/identities as a map keyed by Id(true) ("---" = primary).
func (s *Server) loadIdentitiesMap(dir string) map[string]*identityModel {
	path := filepath.Join(dir, "identities")
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]*identityModel{}
	}
	raw := map[string]*identityModel{}
	if json.Unmarshal(b, &raw) != nil {
		return map[string]*identityModel{}
	}
	return raw
}

func (s *Server) saveIdentitiesMap(dir string, m map[string]*identityModel) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "identities"), b, 0o600)
}

// DoIdentityUpdate stores/updates one identity (Actions\Accounts::DoIdentityUpdate
// + Providers/Identities FileIdentities). Accepts both JSON body and FormData
// (the popup submits multipart FormData).
func (s *Server) DoIdentityUpdate(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	p := map[string]any(c.P)
	email, _ := p["Email"].(string)
	if strings.TrimSpace(email) == "" {
		return nil, &APIError{NotifInvalidInput, "Invalid input argument"}
	}
	// PHP: IDN::emailToAscii — keep ASCII form (punycode conversion is a no-op
	// for the overwhelmingly ASCII case; storage uses the ASCII email).
	id, _ := p["Id"].(string)
	m := s.loadIdentitiesMap(acc.LocalDir)
	key := id
	if key == "" {
		key = "---"
	}
	// PHP Identities::UpdateIdentity overwrites the entry wholesale with the
	// submitted model (missing fields become empty).
	m[key] = &identityModel{
		Id:                    id,
		Label:                 paramStr(p, "Label"),
		Email:                 strings.TrimSpace(email),
		Name:                  paramStr(p, "Name"),
		ReplyTo:               paramStr(p, "ReplyTo"),
		Bcc:                   paramStr(p, "Bcc"),
		Signature:             paramStr(p, "Signature"),
		SignatureInsertBefore: paramBool(p, "SignatureInsertBefore"),
		SentFolder:            paramStr(p, "sentFolder"),
		PgpEncrypt:            paramBool(p, "pgpEncrypt"),
		PgpSign:               paramBool(p, "pgpSign"),
		SmimeKey:              paramStr(p, "smimeKey"),
		SmimeCertificate:      paramStr(p, "smimeCertificate"),
		SmimeCertificateChain: paramStr(p, "smimeCertificateChain"),
	}
	if err := s.saveIdentitiesMap(acc.LocalDir, m); err != nil {
		return false, nil
	}
	return true, nil
}

func paramStr(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

// DoIdentityDelete removes a non-primary identity (Actions\Accounts::DoIdentityDelete).
func (s *Server) DoIdentityDelete(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	sId := strings.TrimSpace(c.paramStr("idToDelete"))
	if sId == "" {
		return nil, &APIError{NotifUnknownError, "Unknown error"}
	}
	m := s.loadIdentitiesMap(acc.LocalDir)
	if id, ok := m[sId]; ok && id.Id == "" {
		// primary account identity is never removed (PHP IsAccountIdentities)
		return true, nil
	}
	delete(m, sId)
	if err := s.saveIdentitiesMap(acc.LocalDir, m); err != nil {
		return false, nil
	}
	return true, nil
}

// folderInformationJSON reproduces MailSo Imap FolderInformation::jsonSerialize().
func folderInformationJSON(name string, st *imapx.StatusData) map[string]any {
	return map[string]any{
		"id":           nil,
		"name":         name,
		"uidNext":      st.UIDNext,
		"uidValidity":  st.UIDValidity,
		"totalEmails":  st.Total,
		"unreadEmails": st.Unseen,
	}
}

// DoFolderInformationMultiply returns STATUS for several folders at once.
func (s *Server) DoFolderInformationMultiply(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	raw, _ := c.P["folders"].([]any)
	if len(raw) == 0 {
		return []any{}, nil
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	seen := map[string]bool{}
	res := []any{}
	for _, f := range raw {
		name, _ := f.(string)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		st, err := cl.Status(name)
		if err != nil {
			continue
		}
		res = append(res, folderInformationJSON(name, st))
	}
	return res, nil
}
