package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SSLBlock is the per-connection SSL options in a domain config.
type SSLBlock struct {
	VerifyPeer         *bool `json:"verify_peer"`
	VerifyPeerName     *bool `json:"verify_peer_name"`
	AllowSelfSigned    *bool `json:"allow_self_signed"`
	SNIEnabled         *bool `json:"SNI_enabled"`
	DisableCompression *bool `json:"disable_compression"`
	SecurityLevel      *int  `json:"security_level"`
}

// Conn is a common connection block for IMAP/SMTP/Sieve.
type Conn struct {
	Host       string   `json:"host"`
	Port       int      `json:"port"`
	Type       int      `json:"type"` // 0=no ssl, 1=ssl, 2=starttls
	Timeout    int      `json:"timeout"`
	ShortLogin bool     `json:"shortLogin"`
	LowerLogin bool     `json:"lowerLogin"`
	StripLogin string   `json:"stripLogin"`
	SASL       []string `json:"sasl"`
	SSL        SSLBlock `json:"ssl"`

	// SMTP specific
	UseAuth       *bool `json:"useAuth,omitempty"`
	SetSender     *bool `json:"setSender,omitempty"`
	UsePhpMail    *bool `json:"usePhpMail,omitempty"`
	AuthPlainLine *bool `json:"authPlainLine,omitempty"`

	// Sieve specific
	Enabled     *bool `json:"enabled,omitempty"`
	AuthLiteral *bool `json:"authLiteral,omitempty"`

	// IMAP specific
	UseExpungeAllOnDelete *bool    `json:"use_expunge_all_on_delete,omitempty"`
	FastSimpleSearch      *bool    `json:"fast_simple_search,omitempty"`
	ForceSelect           *bool    `json:"force_select,omitempty"`
	MessageAllHeaders     *bool    `json:"message_all_headers,omitempty"`
	MessageListLimit      *int     `json:"message_list_limit,omitempty"`
	SearchFilter          string   `json:"search_filter,omitempty"`
	SpamHeaders           string   `json:"spam_headers,omitempty"`
	VirusHeaders          string   `json:"virus_headers,omitempty"`
	DisabledCapabilities  []string `json:"disabled_capabilities,omitempty"`
}

// Domain is one domains/<name>.json config.
type Domain struct {
	Name      string          `json:"-"`
	IMAP      Conn            `json:"IMAP"`
	SMTP      Conn            `json:"SMTP"`
	Sieve     Conn            `json:"Sieve"`
	WhiteList json.RawMessage `json:"whiteList,omitempty"`

	// raw keeps unknown/future keys for round-trip save
	raw map[string]json.RawMessage
}

// Domains is the loaded set keyed by lowercase name.
type Domains struct {
	dir    string
	byName map[string]*Domain
}

// LoadDomains reads all *.json files from dataDir/domains.
func LoadDomains(dataDir string) (*Domains, error) {
	dir := filepath.Join(dataDir, "domains")
	d := &Domains{dir: dir, byName: make(map[string]*Domain)}
	return d, d.Reload()
}

// Reload rescans the domains directory (after admin CRUD).
func (d *Domains) Reload() error {
	byName := make(map[string]*Domain)
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		if os.IsNotExist(err) {
			d.byName = byName
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		name := decodeFileName(strings.TrimSuffix(e.Name(), ".json"))
		dom, err := loadDomain(filepath.Join(d.dir, e.Name()), name)
		if err != nil {
			return err
		}
		byName[strings.ToLower(name)] = dom
	}
	d.byName = byName
	return nil
}

func decodeFileName(s string) string {
	if s == "default" {
		return "*"
	}
	return strings.ReplaceAll(s, "_wildcard_", "*")
}

func encodeFileName(s string) string {
	if s == "*" {
		return "default"
	}
	return strings.ReplaceAll(strings.ToLower(s), "*", "_wildcard_")
}

func loadDomain(path, name string) (*Domain, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dom := &Domain{Name: name}
	if err := json.Unmarshal(b, dom); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &dom.raw); err != nil {
		return nil, err
	}
	return dom, nil
}

// Get returns domain config by name (case-insensitive), nil if absent.
func (d *Domains) Get(name string) *Domain {
	return d.byName[strings.ToLower(name)]
}

// List returns all loaded domains.
func (d *Domains) List() []*Domain {
	res := make([]*Domain, 0, len(d.byName))
	for _, v := range d.byName {
		res = append(res, v)
	}
	return res
}

// Dir returns the domains directory path.
func (d *Domains) Dir() string { return d.dir }

// Disabled reads the domains/disabled file.
func (d *Domains) Disabled() []string {
	b, err := os.ReadFile(filepath.Join(d.dir, "disabled"))
	if err != nil {
		return nil
	}
	var res []string
	for _, line := range strings.FieldsFunc(string(b), func(r rune) bool { return r == ',' || r == '\n' }) {
		line = strings.ToLower(strings.TrimSpace(line))
		if line != "" && !containsStr(res, line) {
			res = append(res, line)
		}
	}
	return res
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// SetDisabled adds/removes a name in the disabled file (PHP Disable parity).
func (d *Domains) SetDisabled(name string, disable bool) bool {
	name = strings.ToLower(name)
	list := d.Disabled()
	out := make([]string, 0, len(list)+1)
	for _, x := range list {
		if x != name {
			out = append(out, x)
		}
	}
	if disable {
		out = append(out, name)
	}
	seen := make(map[string]bool)
	uniq := out[:0]
	for _, x := range out {
		if !seen[x] {
			seen[x] = true
			uniq = append(uniq, x)
		}
	}
	if err := os.WriteFile(filepath.Join(d.dir, "disabled"), []byte(strings.Join(uniq, "\n")), 0o644); err != nil {
		return false
	}
	return true
}

// IsDisabled reports whether a domain name is in the disabled list.
func (d *Domains) IsDisabled(name string) bool {
	return containsStr(d.Disabled(), strings.ToLower(name))
}

// AliasTarget reads domains/<name>.alias content (target domain).
func (d *Domains) AliasTarget(name string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(d.dir, encodeFileName(name)+".alias"))
	if err != nil {
		return "", false
	}
	t := strings.TrimSpace(string(b))
	return t, t != ""
}

// SaveAlias writes domains/<name>.alias.
func (d *Domains) SaveAlias(name, target string) error {
	name = encodeFileName(strings.ToLower(name))
	if name == "" {
		return os.ErrInvalid
	}
	return os.WriteFile(filepath.Join(d.dir, name+".alias"), []byte(strings.ToLower(target)), 0o644)
}

// SaveFile writes domains/<name>.json with pretty JSON and reloads.
func (d *Domains) SaveFile(name string, data []byte) error {
	base := encodeFileName(strings.ToLower(name))
	if base == "" {
		return os.ErrInvalid
	}
	d.DeleteAll(name)
	if err := os.WriteFile(filepath.Join(d.dir, base+".json"), data, 0o644); err != nil {
		return err
	}
	return d.Reload()
}

// DeleteAll removes json/ini/alias files for a domain.
func (d *Domains) DeleteAll(name string) bool {
	base := filepath.Join(d.dir, encodeFileName(strings.ToLower(name)))
	ok := true
	for _, ext := range []string{".json", ".ini", ".alias"} {
		if err := os.Remove(base + ext); err != nil && !os.IsNotExist(err) {
			ok = false
		}
	}
	_ = d.Reload()
	return ok
}

// RawLoad returns the raw JSON file content for a domain name.
func (d *Domains) RawLoad(name string) ([]byte, bool) {
	b, err := os.ReadFile(filepath.Join(d.dir, encodeFileName(strings.ToLower(name))+".json"))
	if err != nil {
		return nil, false
	}
	return b, true
}

// AdminList mirrors DefaultDomain::GetList: plain domains, aliases, wildcards.
func (d *Domains) AdminList(includeAliases bool) []map[string]any {
	disabled := d.Disabled()
	entries, _ := os.ReadDir(d.dir)
	type item struct {
		name  string
		alias bool
		wild  bool
	}
	var plain, wild []item
	aliases := make(map[string]bool)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		isAlias := strings.HasSuffix(n, ".alias")
		isJSON := strings.HasSuffix(n, ".json")
		isINI := strings.HasSuffix(n, ".ini")
		if !isAlias && !isJSON && !isINI {
			continue
		}
		base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(n, ".alias"), ".json"), ".ini")
		name := decodeFileName(base)
		if isAlias {
			if includeAliases {
				aliases[name] = true
			}
			continue
		}
		it := item{name: name}
		if strings.Contains(name, "*") {
			it.wild = true
			wild = append(wild, it)
		} else {
			plain = append(plain, it)
		}
	}
	sort.Slice(plain, func(i, j int) bool { return plain[i].name < plain[j].name })
	sort.Slice(wild, func(i, j int) bool { return wild[i].name > wild[j].name })
	var aliasNames []string
	for a := range aliases {
		aliasNames = append(aliasNames, a)
	}
	sort.Strings(aliasNames)

	res := make([]map[string]any, 0, len(plain)+len(aliasNames)+len(wild))
	add := func(name string, alias bool) {
		res = append(res, map[string]any{
			"name":     name,
			"disabled": containsStr(disabled, strings.ToLower(name)),
			"alias":    alias,
		})
	}
	for _, it := range plain {
		add(it.name, false)
	}
	for _, a := range aliasNames {
		add(a, true)
	}
	for _, it := range wild {
		add(it.name, false)
	}
	return res
}

// Resolve finds the domain for an email address:
// exact name → wildcard (*.parent) → '*' (default file). Disabled entries skip.
func (d *Domains) Resolve(email string) *Domain {
	domain := ""
	if at := strings.LastIndex(email, "@"); at >= 0 {
		domain = strings.ToLower(email[at+1:])
	}
	if domain == "" {
		return d.Get("*")
	}
	if dom := d.Get(domain); dom != nil && !d.IsDisabled(domain) {
		return dom
	}
	// alias
	if target, ok := d.AliasTarget(domain); ok && !d.IsDisabled(domain) {
		if dom := d.Get(target); dom != nil && !d.IsDisabled(target) {
			return dom
		}
	}
	// wildcards: longest "*.suffix" matching
	best, bestLen := "", -1
	for name := range d.byName {
		if !strings.HasPrefix(name, "*.") {
			continue
		}
		suffix := name[1:] // ".parent.com"
		if strings.HasSuffix(domain, suffix) && len(name) > bestLen {
			if d.IsDisabled(name) {
				continue
			}
			best, bestLen = name, len(name)
		}
	}
	if best != "" {
		return d.Get(best)
	}
	// '*' wildcard (default.json) matches everything else
	if dom := d.Get("*"); dom != nil && !d.IsDisabled("*") {
		return dom
	}
	return nil
}
