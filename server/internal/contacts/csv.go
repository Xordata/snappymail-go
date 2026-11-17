package contacts

import (
	"bytes"
	"encoding/csv"
	"strings"
)

// csvHeaderMap is Utils::$aMap: lowercase normalized CSV header -> vCard target.
// string  -> property name; []string{prop, TYPE}; int -> N part index.
type csvTarget struct {
	prop string   // vCard property name
	typ  string   // optional TYPE param
	nIdx int      // N part index or -1
}

var csvHeaderMap = map[string]csvTarget{
	"title":               {prop: "FN", nIdx: -1},
	"name":                {prop: "FN", nIdx: -1},
	"fullname":            {prop: "FN", nIdx: -1},
	"displayname":         {prop: "FN", nIdx: -1},
	"last":                {nIdx: 0},
	"lastname":            {nIdx: 0},
	"givenname":           {nIdx: 1},
	"first":               {nIdx: 1},
	"firstname":           {nIdx: 1},
	"middle":              {nIdx: 2},
	"middlename":          {nIdx: 2},
	"prefix":              {nIdx: 3},
	"nameprefix":          {nIdx: 3},
	"suffix":              {nIdx: 4},
	"namesuffix":          {nIdx: 4},
	"shortname":           {prop: "NICKNAME", nIdx: -1},
	"nickname":            {prop: "NICKNAME", nIdx: -1},
	"birthday":            {prop: "BDAY", nIdx: -1},
	"mobile":              {prop: "TEL", typ: "CELL", nIdx: -1},
	"mobilephone":         {prop: "TEL", typ: "CELL", nIdx: -1},
	"businessemail":       {prop: "EMAIL", typ: "WORK", nIdx: -1},
	"businessemail2":      {prop: "EMAIL", typ: "WORK", nIdx: -1},
	"businessemail3":      {prop: "EMAIL", typ: "WORK", nIdx: -1},
	"businessphone":       {prop: "TEL", typ: "WORK", nIdx: -1},
	"businessphone2":      {prop: "TEL", typ: "WORK", nIdx: -1},
	"businessphone3":      {prop: "TEL", typ: "WORK", nIdx: -1},
	"businessmobile":      {prop: "TEL", typ: "WORK,CELL", nIdx: -1},
	"businessmobilephone": {prop: "TEL", typ: "WORK,CELL", nIdx: -1},
	"businessweb":         {prop: "URL", typ: "WORK", nIdx: -1},
	"businesswebpage":     {prop: "URL", typ: "WORK", nIdx: -1},
	"businesswebsite":     {prop: "URL", typ: "WORK", nIdx: -1},
	"companyphone":        {prop: "TEL", typ: "WORK", nIdx: -1},
	"companymainphone":    {prop: "TEL", typ: "WORK", nIdx: -1},
	"primaryphone":        {prop: "TEL", typ: "PREF,HOME", nIdx: -1},
	"homephone":           {prop: "TEL", typ: "HOME", nIdx: -1},
	"homephone2":          {prop: "TEL", typ: "HOME", nIdx: -1},
	"homephone3":          {prop: "TEL", typ: "HOME", nIdx: -1},
	"email":               {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"email2":              {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"email3":              {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"homeemail":           {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"homeemail2":          {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"homeemail3":          {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"primaryemail":        {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"primaryemail2":       {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"primaryemail3":       {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"emailaddress":        {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"email2address":       {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"email3address":       {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"personalemail":       {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"personalemail2":      {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"personalemail3":      {prop: "EMAIL", typ: "HOME", nIdx: -1},
	"personalwebsite":     {prop: "URL", typ: "HOME", nIdx: -1},
	"otheremail":          {prop: "EMAIL", nIdx: -1},
	"otherphone":          {prop: "TEL", nIdx: -1},
	"notes":               {prop: "NOTE", nIdx: -1},
	"web":                 {prop: "URL", nIdx: -1},
	"webpage":             {prop: "URL", nIdx: -1},
	"website":             {prop: "URL", nIdx: -1},
}

// knownVCardProps approximates Sabre VCard::$propertyMap keys accepted as raw
// CSV headers (uppercase, spaces/dashes stripped).
var knownVCardProps = map[string]bool{}

func init() {
	for _, p := range []string{
		"N", "FN", "PHOTO", "BDAY", "ADR", "TEL", "EMAIL", "GEO", "TITLE",
		"ROLE", "LOGO", "ORG", "NOTE", "REV", "SOUND", "URL", "UID", "VERSION",
		"KEY", "TZ", "CATEGORIES", "SORT-STRING", "PRODID", "NICKNAME",
		"FBURL", "CAPURI", "CALURI", "CALADRURI", "IMPP", "SOURCE", "XML",
		"ANNIVERSARY", "CLIENTPIDMAP", "LANG", "EZVCARD", "X-CRYPTO",
	} {
		knownVCardProps[p] = true
	}
}

// CsvToContacts parses a CSV address book export into jCards
// (Utils::CsvStreamToContacts parity).
func CsvToContacts(data []byte, delimiter rune) []*JCard {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	r := csv.NewReader(strings.NewReader(string(data)))
	r.Comma = delimiter
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	headers, err := r.Read()
	if err != nil || len(headers) <= 3 {
		return nil
	}

	type col struct {
		prop string
		typ  string
		nIdx int // -1 = not a name part
	}
	cols := make([]col, len(headers))
	for i, h := range headers {
		h = strings.ToUpper(strings.TrimSpace(stripSpacesDashes(h)))
		var c col
		c.nIdx = -1
		if knownVCardProps[h] {
			c.prop = h
		} else if t, ok := csvHeaderMap[strings.ToLower(h)]; ok {
			c.prop, c.typ, c.nIdx = t.prop, t.typ, t.nIdx
		} else {
			c.prop = ""
			c.nIdx = -2 // unknown column, skip
		}
		cols[i] = c
	}

	var out []*JCard
	for {
		row, err := r.Read()
		if err != nil {
			break
		}
		c := &JCard{}
		nParts := []string{"", "", "", "", ""}
		count := 0
		for i, raw := range row {
			if i >= len(cols) || cols[i].nIdx == -2 || cols[i].prop == "" && cols[i].nIdx < 0 {
				continue
			}
			v := strings.TrimSpace(strings.Trim(raw, `"`))
			if v == "" {
				continue
			}
			count++
			col := cols[i]
			if col.nIdx >= 0 {
				nParts[col.nIdx] = v
				continue
			}
			params := map[string]any{}
			if col.typ != "" {
				params["type"] = col.typ
			}
			switch strings.ToLower(col.prop) {
			case "fn", "nickname":
				c.Set(col.prop, "text", v, nil) // PHP assigns ->FN / ->NICKNAME (overwrite)
			default:
				c.Props = append(c.Props, JProp{Name: strings.ToLower(col.prop), Params: params, Type: propType(col.prop), Value: v})
			}
		}
		if count == 0 {
			continue
		}
		if strings.Join(nParts, "") != "" {
			c.Set("n", "text", nParts, nil)
		}
		out = append(out, c)
	}
	return out
}

func propType(prop string) string {
	if strings.EqualFold(prop, "URL") {
		return "uri"
	}
	return "text"
}

func stripSpacesDashes(s string) string {
	return strings.NewReplacer(" ", "", "\t", "", "-", "", "\u00a0", "").Replace(s)
}

// --- CSV export (Utils::VCardToCsv parity) ---

var csvExportHeader = []string{
	"Title", "First Name", "Middle Name", "Last Name", "Nick Name", "Display Name",
	"Company", "Department", "Job Title", "Office Location",
	"E-mail Address", "Notes", "Web Page", "Birthday", "Mobile Phone",
	"Home Email", "Home Phone",
	"Home Street", "Home City", "Home State", "Home Postal Code", "Home Country",
	"Business Email", "Business Phone",
	"Business Street", "Business City", "Business State", "Business Postal Code", "Business Country",
}

func firstOf(c *JCard, field string) string {
	if p := c.GetOne(field); p != nil {
		return p.ValueStr()
	}
	return ""
}

func firstOfType(c *JCard, field, typ string) string {
	for _, p := range c.Get(field) {
		t := strings.ToUpper(p.ParamStr("type"))
		for _, part := range strings.Split(t, ",") {
			if strings.TrimSpace(part) == strings.ToUpper(typ) {
				return p.ValueStr()
			}
		}
	}
	return ""
}

func adrParts(c *JCard, typ string) []string {
	for _, p := range c.Get("adr") {
		t := strings.ToUpper(p.ParamStr("type"))
		for _, part := range strings.Split(t, ",") {
			if strings.TrimSpace(part) == strings.ToUpper(typ) {
				parts := p.Parts()
				for len(parts) < 7 {
					parts = append(parts, "")
				}
				return parts
			}
		}
	}
	return []string{"", "", "", "", "", "", ""}
}

func nParts(c *JCard) []string {
	if p := c.GetOne("n"); p != nil {
		parts := p.Parts()
		for len(parts) < 5 {
			parts = append(parts, "")
		}
		return parts
	}
	return []string{"", "", "", "", ""}
}

// WriteCsvExport renders the whole address book as CSV (VCardToCsv rows).
func WriteCsvExport(b *bytes.Buffer, cards []*JCard) error {
	w := csv.NewWriter(b)
	w.UseCRLF = false
	if err := w.Write(csvExportHeader); err != nil {
		return err
	}
	for _, c := range cards {
		if c == nil {
			continue
		}
		n := nParts(c)
		home := adrParts(c, "HOME")
		work := adrParts(c, "WORK")
		adrStr := func(a []string) string {
			return strings.TrimSpace(strings.Trim(a[1]+"\n"+a[2], "\n"))
		}
		org := ""
		if p := c.GetOne("org"); p != nil {
			if parts := p.Parts(); len(parts) > 0 {
				org = parts[0]
			}
		}
		if err := w.Write([]string{
			firstOf(c, "fn"),   // Title
			n[1], n[2], n[0],   // First/Middle/Last
			firstOf(c, "nickname"),
			firstOf(c, "fn"),   // Display Name
			org, "", "", "",
			firstOf(c, "email"),
			firstOf(c, "note"),
			firstOf(c, "url"),
			firstOf(c, "bday"),
			firstOfType(c, "tel", "CELL"),
			firstOfType(c, "email", "HOME"),
			firstOfType(c, "tel", "HOME"),
			adrStr(home), home[3], home[4], home[5], home[6],
			firstOfType(c, "email", "WORK"),
			firstOfType(c, "tel", "WORK"),
			adrStr(work), work[3], work[4], work[5], work[6],
		}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
