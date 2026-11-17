package contacts

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// schema mirrors Pdo\Schema::sqlite() + PdoSchema::getForDbType('sqlite')
// (versions 1 and 2 merged: tables already carry prop_value_lower).
const schemaVersion = 2

var ddl = []string{
	`CREATE TABLE IF NOT EXISTS rainloop_system (
sys_name text NOT NULL,
value_int integer NOT NULL DEFAULT 0
);`,
	`CREATE UNIQUE INDEX IF NOT EXISTS ui_rainloop_system_sys_name ON rainloop_system (sys_name);`,
	`CREATE TABLE IF NOT EXISTS rainloop_users (
id_user integer NOT NULL PRIMARY KEY,
rl_email text NOT NULL DEFAULT ''
);`,
	`CREATE INDEX IF NOT EXISTS rl_email_rainloop_users_index ON rainloop_users (rl_email);`,
	`CREATE TABLE IF NOT EXISTS rainloop_ab_contacts (
	id_contact     integer NOT NULL PRIMARY KEY,
	id_contact_str text    NOT NULL DEFAULT '',
	id_user        integer NOT NULL,
	display        text    NOT NULL DEFAULT '',
	changed        integer NOT NULL DEFAULT 0,
	deleted        integer NOT NULL DEFAULT 0,
	etag           text    NOT NULL DEFAULT ''
);`,
	`CREATE INDEX IF NOT EXISTS id_user_rainloop_ab_contacts_index ON rainloop_ab_contacts (id_user);`,
	`CREATE TABLE IF NOT EXISTS rainloop_ab_properties (
	id_prop           integer NOT NULL PRIMARY KEY,
	id_contact        integer NOT NULL,
	id_user           integer NOT NULL,
	prop_type         integer NOT NULL,
	prop_type_str     text    NOT NULL DEFAULT '',
	prop_value        text    NOT NULL DEFAULT '',
	prop_value_custom text    NOT NULL DEFAULT '',
	prop_value_lower  text    NOT NULL DEFAULT '',
	prop_frec         integer NOT NULL DEFAULT 0
);`,
	`CREATE INDEX IF NOT EXISTS id_user_rainloop_ab_properties_index ON rainloop_ab_properties (id_user);`,
	`CREATE INDEX IF NOT EXISTS id_user_id_contact_rainloop_ab_properties_index ON rainloop_ab_properties (id_user, id_contact);`,
}

var (
	mu  sync.Mutex
	dbs = map[string]*sql.DB{}
)

// Open returns a cached connection for the SQLite file, creating the schema.
func Open(path string) (*sql.DB, error) {
	mu.Lock()
	defer mu.Unlock()
	if db, ok := dbs[path]; ok {
		return db, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // single-writer SQLite
	for _, q := range ddl {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	// PHP Test() requires getVersion('sqlite-ab-version') > 0.
	_, err = db.Exec(`INSERT INTO rainloop_system (sys_name, value_int)
		SELECT 'sqlite-ab-version_version', ? WHERE NOT EXISTS (
			SELECT 1 FROM rainloop_system WHERE value_int > 0 AND sys_name = 'sqlite-ab-version_version')`, schemaVersion)
	if err != nil {
		db.Close()
		return nil, err
	}
	dbs[path] = db
	return db, nil
}

// Test opens the database and validates the schema (PdoAddressBook::Test parity).
func Test(path string) string {
	db, err := Open(path)
	if err != nil {
		return err.Error()
	}
	var v sql.NullInt64
	err = db.QueryRow(`SELECT MAX(value_int) FROM rainloop_system WHERE sys_name = ?`, "sqlite-ab-version_version").Scan(&v)
	if err != nil || !v.Valid || v.Int64 <= 0 {
		return "Unknown database error"
	}
	return ""
}

// UserID resolves (auto-creating) the rainloop_users row for an email.
func UserID(db *sql.DB, email string) (int64, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return 0, fmt.Errorf("Empty Email argument")
	}
	var id int64
	err := db.QueryRow(`SELECT id_user FROM rainloop_users WHERE rl_email = ?`, email).Scan(&id)
	if err == nil && id > 0 {
		return id, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return 0, err
	}
	res, err := db.Exec(`INSERT INTO rainloop_users (rl_email) VALUES (?)`, email)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Contact is one address book entry.
type Contact struct {
	ID           string          `json:"id"`
	ReadOnly     bool            `json:"readOnly"`
	JCard        []byte          `json:"-"` // jCard JSON
	IdContactStr string          `json:"-"`
	Changed      int64           `json:"-"`
	Etag         string          `json:"-"`
	Parsed       *JCard          `json:"-"`
}

// JSON shape consumed by ContactModel.reviveFromJson.
func (c *Contact) MarshalJSON() ([]byte, error) {
	return marshalContact(c.ID, c.JCard)
}

func marshalContact(id string, jcard []byte) ([]byte, error) {
	if len(jcard) == 0 {
		jcard = []byte(`["vcard",[]]`)
	}
	return []byte(`{"@Object":"Object/Contact","id":` + jsonStr(id) + `,"readOnly":false,"jCard":` + string(jcard) + `}`), nil
}

func jsonStr(s string) string {
	out, _ := json.Marshal(s)
	return string(out)
}

func nowUnix() int64 { return time.Now().Unix() }

// searchLike builds the PHP specialConvertSearchValue ESCAPE '=' pattern.
func searchLike(term string) (string, string) {
	esc := func(s string) string {
		s = strings.ReplaceAll(s, "=", "==")
		s = strings.ReplaceAll(s, "_", "=_")
		s = strings.ReplaceAll(s, "%", "=%")
		return s
	}
	lower := strings.ToLower(term)
	return "%" + esc(term) + "%", "%" + esc(lower) + "%"
}

const searchTypes = "30,15,16,18" // EMAIL, FIRST_NAME, LAST_NAME, NICK_NAME

// GetContacts lists contacts (PHP GetContacts parity, including its Count
// quirk: the count is not filtered by deleted/search-paging).
func GetContacts(db *sql.DB, userID int64, offset, limit int, search string) (int, []*Contact, error) {
	count := 0
	var searchIDs []int64

	if search != "" {
		like, likeLower := searchLike(search)
		q := `SELECT DISTINCT id_contact FROM rainloop_ab_properties WHERE id_user = ? AND prop_type IN (` + searchTypes + `) AND (prop_value LIKE ? ESCAPE '='`
		args := []any{userID, like}
		{
			// PHP adds the lower branch whenever the lowered search is non-empty
			// (strlen of the wrapped pattern is always > 0).
			q += ` OR (prop_value_lower <> '' AND prop_value_lower LIKE ? ESCAPE '=')`
			args = append(args, likeLower)
		}
		q += `)`
		rows, err := db.Query(q, args...)
		if err != nil {
			return 0, nil, err
		}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil && id > 0 {
				searchIDs = append(searchIDs, id)
			}
		}
		rows.Close()
		count = len(searchIDs)
	} else {
		if err := db.QueryRow(`SELECT COUNT(*) FROM rainloop_ab_contacts WHERE id_user = ?`, userID).Scan(&count); err != nil {
			return 0, nil, err
		}
	}

	if count <= 0 {
		return 0, nil, nil
	}

	q := `SELECT c.id_contact, c.id_contact_str, c.display, c.changed, c.etag, p.prop_value
		FROM rainloop_ab_contacts AS c
		LEFT JOIN rainloop_ab_properties AS p ON (p.id_contact = c.id_contact AND p.prop_type = 251)
		WHERE c.deleted = 0 AND c.id_user = ?`
	args := []any{userID}
	if len(searchIDs) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(searchIDs)), ",")
		q += ` AND c.id_contact IN (` + ph + `)`
		for _, id := range searchIDs {
			args = append(args, id)
		}
	}
	q += ` ORDER BY display ASC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := db.Query(q, args...)
	if err != nil {
		return count, nil, err
	}
	defer rows.Close()

	var out []*Contact
	var legacyIDs []int64
	byID := map[int64]*Contact{}
	for rows.Next() {
		var (
			id           int64
			idStr, disp  string
			changed      int64
			etag         string
			jcard        sql.NullString
		)
		if err := rows.Scan(&id, &idStr, &disp, &changed, &etag, &jcard); err != nil {
			return count, nil, err
		}
		c := &Contact{ID: fmt.Sprint(id), IdContactStr: idStr, Changed: changed, Etag: etag}
		if jcard.Valid && jcard.String != "" {
			c.JCard = []byte(jcard.String)
			c.Parsed, _ = ParseJCard(c.JCard)
		} else {
			legacyIDs = append(legacyIDs, id)
		}
		byID[id] = c
		out = append(out, c)
	}

	// Old RainLoop rows without the JCARD blob: rebuild from property rows.
	if len(legacyIDs) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(legacyIDs)), ",")
		args := make([]any, len(legacyIDs))
		for i, id := range legacyIDs {
			args[i] = id
		}
		rows, err := db.Query(`SELECT id_contact, prop_type, prop_type_str, prop_value FROM rainloop_ab_properties WHERE id_contact IN (`+ph+`) ORDER BY id_contact ASC`, args...)
		if err == nil {
			rowsByContact := map[int64][]propRow{}
			for rows.Next() {
				var (
					id           int64
					typ          int
					typeStr      string
					value        string
				)
				if rows.Scan(&id, &typ, &typeStr, &value) == nil {
					rowsByContact[id] = append(rowsByContact[id], propRow{Type: typ, TypeStr: typeStr, Value: value})
				}
			}
			rows.Close()
			for id, prows := range rowsByContact {
				if c, ok := byID[id]; ok {
					jc := RebuildJCard(c.IdContactStr, prows)
					if b, err := jc.Marshal(); err == nil {
						c.JCard = b
						c.Parsed = jc
					}
				}
			}
		}
	}

	return count, out, nil
}

// GetContactByID loads a single live contact.
func GetContactByID(db *sql.DB, userID int64, id int64) (*Contact, error) {
	var (
		idStr, disp string
		changed     int64
		etag        string
		jcard       sql.NullString
	)
	err := db.QueryRow(`SELECT c.id_contact_str, c.display, c.changed, c.etag, p.prop_value
		FROM rainloop_ab_contacts AS c
		LEFT JOIN rainloop_ab_properties AS p ON (p.id_contact = c.id_contact AND p.prop_type = 251)
		WHERE c.id_user = ? AND c.deleted = 0 AND c.id_contact = ? LIMIT 1`, userID, id).
		Scan(&idStr, &disp, &changed, &etag, &jcard)
	if err != nil {
		return nil, err
	}
	c := &Contact{ID: fmt.Sprint(id), IdContactStr: idStr, Changed: changed, Etag: etag}
	if jcard.Valid && jcard.String != "" {
		c.JCard = []byte(jcard.String)
		c.Parsed, _ = ParseJCard(c.JCard)
	}
	return c, nil
}

// SaveContact inserts or updates a contact from its jCard (ContactSave parity).
// idContact == 0 means insert. Returns the numeric id as string.
func SaveContact(db *sql.DB, userID int64, idContact int64, jc *JCard, etag string) (string, error) {
	jcardJSON, err := jc.Marshal()
	if err != nil {
		return "", err
	}
	display := jc.FullName()
	uid := jc.UID()
	changed := nowUnix()

	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	if idContact > 0 {
		if _, err := tx.Exec(`UPDATE rainloop_ab_contacts SET id_contact_str = ?, display = ?, changed = ?, etag = ? WHERE id_user = ? AND id_contact = ?`,
			uid, display, changed, etag, userID, idContact); err != nil {
			return "", err
		}
		if _, err := tx.Exec(`DELETE FROM rainloop_ab_properties WHERE id_user = ? AND id_contact = ?`, userID, idContact); err != nil {
			return "", err
		}
	} else {
		res, err := tx.Exec(`INSERT INTO rainloop_ab_contacts (id_user, id_contact_str, display, changed, etag) VALUES (?, ?, ?, ?, ?)`,
			userID, uid, display, changed, etag)
		if err != nil {
			return "", err
		}
		idContact, err = res.LastInsertId()
		if err != nil || idContact <= 0 {
			return "", fmt.Errorf("lastInsertId failed")
		}
	}

	// preserve per-email frec on update (getContactFreq parity)
	freq := map[string]int64{}
	rows, err := tx.Query(`SELECT prop_value, prop_frec FROM rainloop_ab_properties WHERE id_user = ? AND id_contact = ? AND prop_type = 30`, userID, idContact)
	if err == nil {
		for rows.Next() {
			var v string
			var f int64
			if rows.Scan(&v, &f) == nil && v != "" && f > 0 {
				freq[v] = f
			}
		}
		rows.Close()
	}

	stmt, err := tx.Prepare(`INSERT INTO rainloop_ab_properties (id_contact, id_user, prop_type, prop_type_str, prop_value, prop_value_lower, prop_value_custom, prop_frec) VALUES (?, ?, ?, ?, ?, ?, '', ?)`)
	if err != nil {
		return "", err
	}
	defer stmt.Close()
	for _, r := range legacyProps(jc, jcardJSON) {
		f := int64(0)
		if r.Type == PropEmail {
			f = freq[r.Value]
		}
		if _, err := stmt.Exec(idContact, userID, r.Type, r.TypeStr, r.Value, r.ValueLow, f); err != nil {
			return "", err
		}
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}
	return fmt.Sprint(idContact), nil
}

// DeleteContacts soft-deletes contacts (DeleteContacts parity: properties are
// removed, the row is flagged deleted=1).
func DeleteContacts(db *sql.DB, userID int64, ids []int64) bool {
	if len(ids) == 0 {
		return false
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)+1)
	args = append(args, userID)
	for _, id := range ids {
		args = append(args, id)
	}
	if _, err := db.Exec(`DELETE FROM rainloop_ab_properties WHERE id_user = ? AND id_contact IN (`+ph+`)`, args...); err != nil {
		return false
	}
	args2 := []any{nowUnix(), userID}
	for _, id := range ids {
		args2 = append(args2, id)
	}
	if _, err := db.Exec(`UPDATE rainloop_ab_contacts SET deleted = 1, changed = ? WHERE id_user = ? AND id_contact IN (`+ph+`)`, args2...); err != nil {
		return false
	}
	return true
}

// suggestion mirrors the PHP GetSuggestions result rows.
type suggestion struct {
	idContact int64
	idProp    int64
	propType  int
	propValue string
}

// GetSuggestions returns [email, name] pairs (GetSuggestions parity).
func GetSuggestions(db *sql.DB, userID int64, search string, limit int) [][2]string {
	search = strings.TrimSpace(search)
	if search == "" {
		return nil
	}
	like, likeLower := searchLike(search)
	q := `SELECT id_contact, id_prop, prop_type, prop_value FROM rainloop_ab_properties WHERE id_user = ? AND prop_type IN (` + searchTypes + `) AND (prop_value LIKE ? ESCAPE '='`
	args := []any{userID, like}
	{
		q += ` OR (prop_value_lower <> '' AND prop_value_lower LIKE ? ESCAPE '=')`
		args = append(args, likeLower)
	}
	q += `)`
	q += ` ORDER BY prop_frec DESC LIMIT ?`
	args = append(args, limit)

	rows, err := db.Query(q, args...)
	if err != nil {
		return nil
	}
	var hits []suggestion
	idContacts := map[int64]bool{}
	idProps := map[int64]bool{}
	allAccess := map[int64][]int{}
	for rows.Next() {
		var s suggestion
		if rows.Scan(&s.idContact, &s.idProp, &s.propType, &s.propValue) != nil {
			continue
		}
		if s.idContact > 0 && s.idProp > 0 {
			hits = append(hits, s)
			idContacts[s.idContact] = true
			idProps[s.idProp] = true
			if s.propType == PropLastName || s.propType == PropFirstName || s.propType == PropNickName {
				allAccess[s.idContact] = append(allAccess[s.idContact], s.propType)
			}
		}
	}
	rows.Close()

	if len(idContacts) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(idContacts))
	for id := range idContacts {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args2 := make([]any, len(ids))
	for i, id := range ids {
		args2[i] = id
	}
	rows2, err := db.Query(`SELECT id_prop, id_contact, prop_type, prop_value FROM rainloop_ab_properties WHERE prop_type IN (`+searchTypes+`) AND id_contact IN (`+ph+`)`, args2...)
	if err != nil {
		return nil
	}
	defer rows2.Close()

	type namePair struct{ first, last string }
	names := map[int64]*namePair{}
	nicks := map[int64]string{}
	emails := map[int64][]string{}
	for rows2.Next() {
		var (
			idProp, idContact int64
			typ               int
			value             string
		)
		if rows2.Scan(&idProp, &idContact, &typ, &value) != nil {
			continue
		}
		switch typ {
		case PropNickName:
			nicks[idContact] = value
		case PropLastName, PropFirstName:
			if names[idContact] == nil {
				names[idContact] = &namePair{}
			}
			if typ == PropFirstName {
				names[idContact].first = value
			} else {
				names[idContact].last = value
			}
		case PropEmail:
			if idProps[idProp] || len(allAccess[idContact]) > 0 {
				emails[idContact] = append(emails[idContact], value)
			}
		}
	}

	var result [][2]string
	// deterministic order like PHP (insertion order of $aEmails = query order)
	order := []int64{}
	for _, h := range hits {
		found := false
		for _, id := range order {
			if id == h.idContact {
				found = true
				break
			}
		}
		if !found {
			order = append(order, h.idContact)
		}
	}
	for _, id := range order {
		list, ok := emails[id]
		if !ok {
			continue
		}
		acc := allAccess[id]
		name := ""
		if names[id] != nil {
			name = strings.TrimSpace(names[id].first + " " + names[id].last)
		}
		if len(acc) > 0 {
			hasName := false
			hasNick := false
			for _, t := range acc {
				if t == PropFirstName || t == PropLastName {
					hasName = true
				}
				if t == PropNickName {
					hasNick = true
				}
			}
			nick := nicks[id]
			for _, e := range list {
				if e == "" {
					continue
				}
				switch {
				case hasName:
					result = append(result, [2]string{e, name})
				case hasNick:
					result = append(result, [2]string{e, nick})
				default:
					result = append(result, [2]string{e, ""})
				}
			}
		} else {
			if name == "" {
				name = nicks[id]
			}
			for _, e := range list {
				result = append(result, [2]string{e, name})
			}
		}
	}
	if len(result) > limit {
		result = result[:limit]
	}
	return result
}

// IncFrec bumps prop_frec for the given addresses and optionally auto-creates
// contacts for unknown ones (IncFrec parity). Emails are "Name <addr>" strings.
func IncFrec(db *sql.DB, userID int64, emails []string, createAuto bool) bool {
	parsed := parseEmailList(emails)
	if len(parsed) == 0 {
		return false
	}

	var toUpdate []string
	if createAuto {
		exists := map[string]bool{}
		rows, err := db.Query(`SELECT prop_value FROM rainloop_ab_properties WHERE id_user = ? AND prop_type = 30`, userID)
		if err == nil {
			for rows.Next() {
				var v string
				if rows.Scan(&v) == nil && v != "" {
					exists[strings.ToLower(strings.TrimSpace(v))] = true
				}
			}
			rows.Close()
		}
		for _, e := range parsed {
			toUpdate = append(toUpdate, e.addr)
			if !exists[strings.ToLower(e.addr)] {
				jc := BuildFromNameEmail(e.addr, e.name)
				if jc.GetOne("email") != nil || jc.GetOne("n") != nil {
					_, _ = SaveContact(db, userID, 0, jc, "")
				}
			}
		}
	} else {
		for _, e := range parsed {
			toUpdate = append(toUpdate, e.addr)
		}
	}
	if len(toUpdate) == 0 {
		return false
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(toUpdate)), ",")
	args := append([]any{userID, PropEmail}, stringsToAny(toUpdate)...)
	res, err := db.Exec(`UPDATE rainloop_ab_properties SET prop_frec = prop_frec + 1 WHERE id_user = ? AND prop_type = ? AND prop_value IN (`+ph+`)`, args...)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n >= 0
}

type emailItem struct{ addr, name string }

// parseEmailList parses "Display Name <addr@host>" forms (MailSo Email::Parse
// approximation good enough for frec bookkeeping).
func parseEmailList(items []string) []emailItem {
	var out []emailItem
	seen := map[string]bool{}
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		var name, addr string
		if i := strings.LastIndexByte(it, '<'); i >= 0 && strings.HasSuffix(it, ">") {
			name = strings.Trim(strings.TrimSpace(it[:i]), `"`)
			addr = strings.TrimSpace(it[i+1 : len(it)-1])
		} else {
			addr = strings.Trim(it, `<>`)
		}
		if addr == "" || !strings.Contains(addr, "@") {
			continue
		}
		key := strings.ToLower(addr)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, emailItem{addr: addr, name: name})
	}
	return out
}

func stringsToAny(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// AllForExport returns every contact row for the user (Export parity: includes
// soft-deleted rows, ordered by deleted DESC, only rows with a UID).
func AllForExport(db *sql.DB, userID int64) []*Contact {
	rows, err := db.Query(`SELECT c.id_contact, c.id_contact_str, c.changed, c.etag, p.prop_value
		FROM rainloop_ab_contacts AS c
		LEFT JOIN rainloop_ab_properties AS p ON (p.id_contact = c.id_contact AND p.prop_type = 251)
		WHERE c.id_user = ? ORDER BY c.deleted DESC`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*Contact
	for rows.Next() {
		var (
			id      int64
			idStr   string
			changed int64
			etag    string
			jcard   sql.NullString
		)
		if rows.Scan(&id, &idStr, &changed, &etag, &jcard) != nil {
			continue
		}
		if idStr == "" {
			continue
		}
		c := &Contact{ID: fmt.Sprint(id), IdContactStr: idStr, Changed: changed, Etag: etag}
		if jcard.Valid && jcard.String != "" {
			c.JCard = []byte(jcard.String)
			c.Parsed, _ = ParseJCard(c.JCard)
		}
		out = append(out, c)
	}
	return out
}

// NewUUID exposes UUID generation for import paths.
func NewUUID() string { return uuid.NewString() }
