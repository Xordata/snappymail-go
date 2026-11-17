// Package contacts implements the SnappyMail address book on SQLite with a
// schema identical to the PHP PDO provider (rainloop_ab_contacts /
// rainloop_ab_properties), so a database file stays interchangeable with PHP.
package contacts

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Property type numbers (RainLoop\Providers\AddressBook\Enumerations\PropertyType).
const (
	PropUID        = 9
	PropFullname   = 10
	PropFirstName  = 15
	PropLastName   = 16
	PropMiddleName = 17
	PropNickName   = 18
	PropNamePrefix = 20
	PropNameSuffix = 21
	PropEmail      = 30
	PropPhone      = 31
	PropWebPage    = 32
	PropNote       = 110
	PropJCard      = 251
)

// JProp is one jCard property: [name, params, type, value].
type JProp struct {
	Name   string
	Params map[string]any
	Type   string
	Value  any // string or []string (structured)
}

// ValueStr returns the flat string form of the value.
func (p JProp) ValueStr() string {
	switch v := p.Value.(type) {
	case string:
		return v
	case []string:
		return strings.Join(v, ",")
	}
	return ""
}

// Parts returns the structured value parts (single-element for plain text).
func (p JProp) Parts() []string {
	switch v := p.Value.(type) {
	case []string:
		return v
	case string:
		return []string{v}
	}
	return nil
}

// ParamStr returns a param value as string (arrays joined with commas).
func (p JProp) ParamStr(key string) string {
	switch v := p.Params[key].(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	}
	return ""
}

// JCard is a parsed jCard document: ["vcard", [[name, params, type, value], ...]].
type JCard struct {
	Props []JProp
}

// ParseJCard decodes a jCard JSON document.
func ParseJCard(raw []byte) (*JCard, error) {
	var top []any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("jCard: %w", err)
	}
	if len(top) < 2 {
		return nil, fmt.Errorf("jCard: too short")
	}
	if name, _ := top[0].(string); !strings.EqualFold(name, "vcard") {
		return nil, fmt.Errorf("jCard: not a vcard")
	}
	list, _ := top[1].([]any)
	c := &JCard{}
	for _, item := range list {
		arr, _ := item.([]any)
		if len(arr) < 4 {
			continue
		}
		name, _ := arr[0].(string)
		if name == "" {
			continue
		}
		p := JProp{Name: strings.ToLower(name)}
		if params, ok := arr[1].(map[string]any); ok {
			p.Params = make(map[string]any, len(params))
			for k, v := range params {
				p.Params[strings.ToLower(k)] = v
			}
		} else {
			p.Params = map[string]any{}
		}
		p.Type, _ = arr[2].(string)
		switch v := arr[3].(type) {
		case string:
			p.Value = v
		case []any:
			parts := make([]string, 0, len(v))
			for _, x := range v {
				parts = append(parts, toStr(x))
			}
			p.Value = parts
		default:
			p.Value = toStr(v)
		}
		c.Props = append(c.Props, p)
	}
	return c, nil
}

func toStr(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.10f", t), "0"), ".")
	case bool:
		if t {
			return "true"
		}
		return "false"
	case nil:
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Marshal renders the jCard document back to JSON.
func (c *JCard) Marshal() ([]byte, error) {
	props := make([][]any, 0, len(c.Props))
	for _, p := range c.Props {
		typ := p.Type
		if typ == "" {
			typ = "text"
		}
		props = append(props, []any{p.Name, p.Params, typ, p.Value})
	}
	return json.Marshal([]any{"vcard", props})
}

// Get returns all properties with the given (lowercase) field name.
func (c *JCard) Get(field string) []JProp {
	field = strings.ToLower(field)
	var out []JProp
	for _, p := range c.Props {
		if p.Name == field {
			out = append(out, p)
		}
	}
	return out
}

// GetOne returns the first property with the given field name.
func (c *JCard) GetOne(field string) *JProp {
	g := c.Get(field)
	if len(g) == 0 {
		return nil
	}
	return &g[0]
}

// Set replaces all properties of a field (or removes them when value is nil).
func (c *JCard) Set(name, typ string, value any, params map[string]any) {
	name = strings.ToLower(name)
	out := c.Props[:0]
	for _, p := range c.Props {
		if p.Name != name {
			out = append(out, p)
		}
	}
	c.Props = out
	if value != nil {
		if params == nil {
			params = map[string]any{}
		}
		c.Props = append(c.Props, JProp{Name: name, Params: params, Type: typ, Value: value})
	}
}

// Normalize applies the PHP setVCard()/DoContactSave() mutations:
// version 4.0, PRODID, REV and a default X-CRYPTO property.
func (c *JCard) Normalize(revUTC string, prodID string) {
	c.Set("version", "text", "4.0", nil)
	if prodID != "" {
		c.Set("prodid", "text", prodID, nil)
	}
	if revUTC != "" {
		c.Set("rev", "date-time", revUTC, nil)
	}
	if c.GetOne("x-crypto") == nil {
		c.Props = append(c.Props, JProp{Name: "x-crypto", Params: map[string]any{
			"allowed":     "PGP/INLINE,PGP/MIME,S/MIME,S/MIMEOpaque",
			"signpref":    "Ask",
			"encryptpref": "Ask",
		}, Type: "text", Value: ""})
	}
}

// UID returns the UID value or generates a new one (PHP setVCard parity:
// IdContactStr gets the generated UUID but the vCard itself is left alone).
func (c *JCard) UID() string {
	if p := c.GetOne("uid"); p != nil {
		if s := strings.TrimSpace(p.ValueStr()); s != "" {
			return s
		}
	}
	return uuid.NewString()
}

// FullName returns the FN value (display column in PHP).
func (c *JCard) FullName() string {
	if p := c.GetOne("fn"); p != nil {
		return strings.TrimSpace(p.ValueStr())
	}
	return ""
}

// propRow is one rainloop_ab_properties record derived from the jCard.
type propRow struct {
	Type     int
	TypeStr  string
	Value    string
	ValueLow string
}

// legacyProps reproduces Legacy::VCardToProperties: JCARD blob, FULLNAME,
// N parts, then EMAIL / URL / TEL rows sorted by PREF+value.
func legacyProps(c *JCard, jcardJSON []byte) []propRow {
	rows := []propRow{{Type: PropJCard, Value: string(jcardJSON), ValueLow: strings.ToLower(string(jcardJSON))}}

	add := func(typ int, v string) {
		v = strings.TrimSpace(v)
		if v != "" {
			rows = append(rows, propRow{Type: typ, Value: v, ValueLow: strings.ToLower(v)})
		}
	}
	add(PropFullname, c.FullName())

	if n := c.GetOne("n"); n != nil {
		parts := n.Parts()
		get := func(i int) string {
			if i < len(parts) {
				return parts[i]
			}
			return ""
		}
		add(PropLastName, get(0))
		add(PropFirstName, get(1))
		add(PropMiddleName, get(2))
		add(PropNamePrefix, get(3))
		add(PropNameSuffix, get(4))
	}

	multi := func(field string, typ int) {
		type item struct {
			key string
			row propRow
		}
		var items []item
		for _, p := range c.Get(field) {
			v := strings.TrimSpace(p.ValueStr())
			if v == "" {
				continue
			}
			pref := 100
			if pv := p.ParamStr("pref"); pv != "" {
				n := 0
				fmt.Sscanf(pv, "%d", &n)
				if n < 1 {
					n = 1
				}
				if n > 100 {
					n = 100
				}
				pref = n
			}
			items = append(items, item{
				key: fmt.Sprintf("%03d%s", pref, v),
				row: propRow{Type: typ, TypeStr: p.ParamStr("type"), Value: v, ValueLow: strings.ToLower(v)},
			})
		}
		// PHP ksort on pref+value keys
		for i := 1; i < len(items); i++ {
			for j := i; j > 0 && items[j].key < items[j-1].key; j-- {
				items[j], items[j-1] = items[j-1], items[j]
			}
		}
		for _, it := range items {
			rows = append(rows, it.row)
		}
	}
	multi("email", PropEmail)
	multi("url", PropWebPage)
	multi("tel", PropPhone)

	return rows
}

// RebuildJCard reconstructs a jCard from legacy property rows for contacts
// stored by old RainLoop versions without the JCARD blob.
func RebuildJCard(display string, rows []propRow) *JCard {
	c := &JCard{}
	c.Set("version", "text", "4.0", nil)
	nParts := []string{"", "", "", "", ""}
	nSet := false
	for _, r := range rows {
		switch r.Type {
		case PropFullname:
			c.Set("fn", "text", r.Value, nil)
		case PropLastName:
			nParts[0], nSet = r.Value, true
		case PropFirstName:
			nParts[1], nSet = r.Value, true
		case PropMiddleName:
			nParts[2], nSet = r.Value, true
		case PropNamePrefix:
			nParts[3], nSet = r.Value, true
		case PropNameSuffix:
			nParts[4], nSet = r.Value, true
		case PropEmail:
			params := map[string]any{}
			if r.TypeStr != "" {
				params["type"] = r.TypeStr
			}
			c.Props = append(c.Props, JProp{Name: "email", Params: params, Type: "text", Value: r.Value})
		case PropPhone:
			params := map[string]any{}
			if r.TypeStr != "" {
				params["type"] = r.TypeStr
			}
			c.Props = append(c.Props, JProp{Name: "tel", Params: params, Type: "text", Value: r.Value})
		case PropWebPage:
			params := map[string]any{}
			if r.TypeStr != "" {
				params["type"] = r.TypeStr
			}
			c.Props = append(c.Props, JProp{Name: "url", Params: params, Type: "uri", Value: r.Value})
		case PropNickName:
			c.Set("nickname", "text", r.Value, nil)
		case PropNote:
			c.Set("note", "text", r.Value, nil)
		case PropUID:
			c.Set("uid", "text", r.Value, nil)
		}
	}
	if nSet {
		c.Set("n", "text", nParts, nil)
	}
	if c.GetOne("fn") == nil && display != "" {
		c.Set("fn", "text", display, nil)
	}
	return c
}

// --- vCard text serialization (for .vcf export) ---

func escText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case ';':
			b.WriteString(`\;`)
		case ',':
			b.WriteString(`\,`)
		case '\r':
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SerializeVCard renders the jCard as vCard 4.0 text (Sabre serialize parity).
func SerializeVCard(c *JCard) string {
	var b strings.Builder
	writeLine(&b, "BEGIN:VCARD")
	writeLine(&b, "VERSION:4.0")
	for _, p := range c.Props {
		if p.Name == "begin" || p.Name == "end" || p.Name == "version" {
			continue
		}
		var sb strings.Builder
		sb.WriteString(strings.ToUpper(p.Name))
		for k, v := range p.Params {
			sv := toStr(v)
			if sv == "" {
				continue
			}
			sb.WriteByte(';')
			sb.WriteString(strings.ToUpper(k))
			sb.WriteByte('=')
			sb.WriteString(sv)
		}
		sb.WriteByte(':')
		switch v := p.Value.(type) {
		case []string:
			for i, part := range v {
				if i > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString(escText(part))
			}
		default:
			sb.WriteString(escText(p.ValueStr()))
		}
		writeLine(&b, sb.String())
	}
	writeLine(&b, "END:VCARD")
	return b.String()
}

// writeLine folds a content line at 75 octets (RFC 6350 3.2).
func writeLine(b *strings.Builder, line string) {
	const max = 75
	for len(line) > max {
		// do not split UTF-8 runes
		cut := max
		for cut > 0 && line[cut]&0xC0 == 0x80 {
			cut--
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n ")
		line = line[cut:]
	}
	b.WriteString(line)
	b.WriteString("\r\n")
}

// --- vCard text parsing (for .vcf import) ---

// ParseVCards splits a .vcf stream into jCard documents.
func ParseVCards(data []byte) []*JCard {
	var cards []*JCard
	var lines []string
	inCard := false
	for _, ln := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if strings.HasPrefix(ln, "BEGIN:VCARD") {
			inCard = true
			lines = nil
			continue
		}
		if !inCard {
			continue
		}
		if strings.HasPrefix(ln, "END:VCARD") {
			inCard = false
			if c := parseVCardLines(lines); c != nil {
				cards = append(cards, c)
			}
			continue
		}
		if ln == "" {
			continue
		}
		if (ln[0] == ' ' || ln[0] == '\t') && len(lines) > 0 {
			lines[len(lines)-1] += ln[1:]
			continue
		}
		lines = append(lines, ln)
	}
	if inCard && len(lines) > 0 {
		if c := parseVCardLines(lines); c != nil {
			cards = append(cards, c)
		}
	}
	return cards
}

var structuredProps = map[string]bool{"n": true, "adr": true, "org": true, "clientpidmap": true}

func parseVCardLines(lines []string) *JCard {
	c := &JCard{}
	for _, ln := range lines {
		name, params, value, ok := splitVCardLine(ln)
		if !ok {
			continue
		}
		name = strings.ToLower(name)
		if name == "version" || name == "begin" || name == "end" {
			continue
		}
		p := JProp{Name: name, Params: params, Type: "text"}
		if name == "url" {
			p.Type = "uri"
		}
		if structuredProps[name] {
			p.Value = splitUnescaped(value, ',')
			p.Type = "text"
		} else {
			p.Value = unescapeVCard(value)
		}
		c.Props = append(c.Props, p)
	}
	if len(c.Props) == 0 {
		return nil
	}
	return c
}

// splitVCardLine splits NAME;P1=V;P2=V:value at the first unescaped ':'.
func splitVCardLine(ln string) (name string, params map[string]any, value string, ok bool) {
	i := indexUnescaped(ln, ':')
	if i < 0 {
		return "", nil, "", false
	}
	head, value := ln[:i], ln[i+1:]
	parts := splitUnescaped(head, ';')
	name = parts[0]
	params = map[string]any{}
	for _, pv := range parts[1:] {
		j := strings.IndexByte(pv, '=')
		if j < 0 {
			continue
		}
		k := strings.ToLower(strings.TrimSpace(pv[:j]))
		v := strings.TrimSpace(pv[j+1:])
		v = strings.Trim(v, `"`)
		if k == "type" {
			params["type"] = strings.ToUpper(v)
		} else {
			params[k] = v
		}
	}
	return name, params, value, true
}

func indexUnescaped(s string, sep byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == sep {
			return i
		}
	}
	return -1
}

func splitUnescaped(s string, sep byte) []string {
	var out []string
	last := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == sep {
			out = append(out, unescapeVCard(s[last:i]))
			last = i + 1
		}
	}
	return append(out, unescapeVCard(s[last:]))
}

func unescapeVCard(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
			case '\\':
				b.WriteByte('\\')
			case ';':
				b.WriteByte(';')
			case ',':
				b.WriteByte(',')
			case ':':
				b.WriteByte(':')
			default:
				b.WriteByte(s[i+1])
			}
			i++
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// BuildFromNameEmail creates a minimal jCard for IncFrec auto-contacts
// (PHP IncFrec: EMAIL + N split of the display name on the first space).
func BuildFromNameEmail(email, display string) *JCard {
	c := &JCard{}
	c.Set("version", "text", "4.0", nil)
	if email != "" {
		c.Props = append(c.Props, JProp{Name: "email", Params: map[string]any{}, Type: "text", Value: email})
	}
	if display != "" {
		first, last := display, ""
		if i := strings.IndexByte(display, ' '); i >= 0 {
			first, last = display[:i], strings.TrimSpace(display[i+1:])
		}
		if first != "" || last != "" {
			c.Set("n", "text", []string{last, first, "", "", ""}, nil)
		}
	}
	return c
}
