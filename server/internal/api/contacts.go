package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"smgo/internal/contacts"
)

// contactsEnabled mirrors GetCapa(Capa::CONTACTS): config [contacts] enable.
// The Go port always has an embedded SQLite driver, so the provider is active
// whenever the capability is on (PHP: enable && PDO driver available).
func (s *Server) contactsEnabled() bool {
	return s.Cfg.Eng.GetBool("contacts", "enable", false)
}

// contactsDBPath resolves the SQLite file (PdoAddressBook::__construct parity):
// sqlite_global (default: true when a global DB file already exists) selects
// APP_PRIVATE_DATA/AddressBook.sqlite (= DataDir), otherwise the file lives
// in the user's home dir.
func (s *Server) contactsDBPath(acc *Account) string {
	globalFile := filepath.Join(s.Cfg.DataDir, "AddressBook.sqlite")
	if _, err := os.Stat(globalFile); err == nil {
		return globalFile
	}
	if s.Cfg.Eng.GetBool("contacts", "sqlite_global", false) {
		return globalFile
	}
	return filepath.Join(acc.StoreDir, "AddressBook.sqlite")
}

// --- JSON actions ---

func (s *Server) registerContactsActions() {
	s.Register("Contacts", s.DoContacts)
	s.Register("ContactSave", s.DoContactSave)
	s.Register("ContactsDelete", s.DoContactsDelete)
	s.Register("Suggestions", s.DoSuggestions)
	s.Register("SaveContactsSyncData", s.DoSaveContactsSyncData)
	s.Register("TestContactsSyncData", s.DoTestContactsSyncData)
	s.Register("ContactsSync", s.DoContactsSync)
}

// DoContacts — Actions\Contacts::DoContacts.
func (s *Server) DoContacts(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	offset := c.paramInt("Offset", 0)
	if offset < 0 {
		offset = 0
	}
	limit := c.paramInt("Limit", 20)
	if limit < 0 {
		limit = 20
	}
	search := strings.TrimSpace(c.paramStr("Search"))

	res := map[string]any{
		"Offset": offset, "Limit": limit, "Count": 0, "Search": search, "List": []any{},
	}
	if !s.contactsEnabled() {
		return res, nil
	}
	db, uid, err := s.openContacts(acc)
	if err != nil {
		return res, nil
	}
	count, list, err := contacts.GetContacts(db, uid, offset, limit, search)
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	items := make([]any, 0, len(list))
	for _, ct := range list {
		items = append(items, ct)
	}
	res["Count"] = count
	res["List"] = items
	return res, nil
}

// DoContactSave — jCard param is the JSON string of a jCard document.
func (s *Server) DoContactSave(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	fail := map[string]any{"ResultID": "", "Result": false}
	jCardStr := c.paramStr("jCard")
	if jCardStr == "" {
		if v, ok := c.P["jCard"]; ok {
			jCardStr = toRawJSON(v)
		}
	}
	if jCardStr == "" || !s.contactsEnabled() {
		return fail, nil
	}
	jc, err := contacts.ParseJCard([]byte(jCardStr))
	if err != nil {
		return fail, nil
	}
	jc.Normalize(time.Now().UTC().Format("20060102T150405Z"), "SnappyMail-"+s.Assets.Version)

	db, uid, err := s.openContacts(acc)
	if err != nil {
		return fail, nil
	}

	var idContact int64
	if raw, ok := c.P["uid"]; ok {
		if n, e := strconv.ParseInt(strings.TrimSpace(fmt.Sprint(raw)), 10, 64); e == nil && n > 0 {
			idContact = n
		}
	}
	newID, err := contacts.SaveContact(db, uid, idContact, jc, "")
	if err != nil {
		return fail, nil
	}
	return map[string]any{"ResultID": newID, "Result": true}, nil
}

// DoContactsDelete — uids: "1,2,3".
func (s *Server) DoContactsDelete(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	if !s.contactsEnabled() {
		return false, nil
	}
	var ids []int64
	switch t := c.P["uids"].(type) {
	case string:
		for _, p := range strings.Split(t, ",") {
			if n, e := strconv.ParseInt(strings.TrimSpace(p), 10, 64); e == nil && n > 0 {
				ids = append(ids, n)
			}
		}
	case []any:
		for _, v := range t {
			if n, e := strconv.ParseInt(fmt.Sprint(v), 10, 64); e == nil && n > 0 {
				ids = append(ids, n)
			}
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	db, uid, err := s.openContacts(acc)
	if err != nil {
		return false, nil
	}
	return contacts.DeleteContacts(db, uid, ids), nil
}

// DoSuggestions — [[email, name], ...] for compose address autocomplete.
func (s *Server) DoSuggestions(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	query := strings.TrimSpace(c.paramStr("Query"))
	limit := s.Cfg.Eng.GetInt("contacts", "suggestions_limit", 20)
	if limit < 5 {
		limit = 5
	}
	out := [][]string{}
	if query == "" || !s.contactsEnabled() {
		return out, nil
	}
	db, uid, err := s.openContacts(acc)
	if err != nil {
		return out, nil
	}
	for _, pair := range contacts.GetSuggestions(db, uid, query, limit) {
		out = append(out, []string{pair[0], pair[1]})
	}
	return out, nil
}

// contactsSyncFile stores the per-user CardDAV sync configuration.
func (s *Server) contactsSyncFile(acc *Account) string {
	return filepath.Join(acc.StoreDir, "contacts_sync")
}

// DoSaveContactsSyncData — stores Mode/User/Url (CardDAV password sync is not
// implemented in the Go port; the field is kept for config round-trips).
func (s *Server) DoSaveContactsSyncData(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	if !s.contactsEnabled() {
		return false, nil
	}
	data := map[string]any{
		"Mode":   c.paramInt("Mode", 0),
		"User":   c.paramStr("User"),
		"Url":    c.paramStr("Url"),
	}
	if pw := c.paramStr("Password"); pw != "" && pw != appDummy {
		data["Password"] = pw
	} else if old := s.readContactsSync(acc); old != nil {
		if p, ok := old["Password"]; ok {
			data["Password"] = p
		}
	}
	b, _ := json.Marshal(data)
	dir := filepath.Dir(s.contactsSyncFile(acc))
	_ = os.MkdirAll(dir, 0o700)
	return os.WriteFile(s.contactsSyncFile(acc), b, 0o600) == nil, nil
}

func (s *Server) readContactsSync(acc *Account) map[string]any {
	b, err := os.ReadFile(s.contactsSyncFile(acc))
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

// DoTestContactsSyncData — CardDAV client is not implemented; PHP parity for
// a failing probe is ClientException ContactsSyncError (140).
func (s *Server) DoTestContactsSyncData(c *Ctx) (any, error) {
	if !s.contactsEnabled() {
		return nil, &APIError{140, "Disallowed"}
	}
	return nil, &APIError{140, "CardDAV synchronization is not supported by the Go port"}
}

// DoContactsSync — same as above (only reachable when allow_sync is on).
func (s *Server) DoContactsSync(c *Ctx) (any, error) {
	if !s.contactsEnabled() {
		return nil, &APIError{140, "Disallowed"}
	}
	return nil, &APIError{140, "CardDAV synchronization is not supported by the Go port"}
}

// --- UploadContacts route (?/UploadContacts/&q[]=/0/) ---

func (s *Server) handleUploadContacts(w http.ResponseWriter, r *http.Request) {
	acc, err := cAccount(s, r)
	if err != nil {
		log.Printf("uploadcontacts: auth err=%v", err)
		writeUploadContactsResult(w, false)
		return
	}
	if !s.contactsEnabled() {
		log.Printf("uploadcontacts: disabled")
		writeUploadContactsResult(w, false)
		return
	}
	const sizeLimit = 5 << 20 // privateUpload('UploadContacts', 5)
	if err := r.ParseMultipartForm(sizeLimit); err != nil {
		log.Printf("uploadcontacts: parse err=%v", err)
		writeUploadContactsResult(w, false)
		return
	}
	file, hdr, err := r.FormFile("uploader")
	if err != nil {
		log.Printf("uploadcontacts: formfile err=%v", err)
		writeUploadContactsResult(w, false)
		return
	}
	defer file.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(file); err != nil || buf.Len() == 0 || buf.Len() > sizeLimit {
		log.Printf("uploadcontacts: read err=%v len=%d", err, buf.Len())
		writeUploadContactsResult(w, false)
		return
	}
	data := buf.Bytes()
	_ = hdr
	log.Printf("uploadcontacts: got %d bytes name=%s", len(data), hdr.Filename)

	db, uid, err := s.openContacts(acc)
	if err != nil {
		writeUploadContactsResult(w, false)
		return
	}

	sniff := strings.ToUpper(string(data[:min(128, len(data))]))
	count := 0
	var cards []*contacts.JCard
	switch {
	case strings.Contains(sniff, "BEGIN:VCARD"):
		cards = contacts.ParseVCards(data)
		log.Printf("uploadcontacts: vcf parsed %d", len(cards))
	case strings.ContainsAny(sniff, ",;"):
		// PHP: ((int)strpos(',',...) > (int)strpos(';',...)) ? ',' : ';'
		// strpos returns false (=>0) when absent.
		iComma := strings.Index(sniff, ",")
		iSemi := strings.Index(sniff, ";")
		if iComma < 0 {
			iComma = 0
		}
		if iSemi < 0 {
			iSemi = 0
		}
		delim := ','
		if !(iComma > iSemi) {
			delim = ';'
		}
		cards = contacts.CsvToContacts(data, delim)
		log.Printf("uploadcontacts: csv parsed %d delim=%c", len(cards), delim)
	default:
		log.Printf("uploadcontacts: sniff no match: %q", sniff[:min(64, len(sniff))])
	}
	for _, jc := range cards {
		jc.Normalize(time.Now().UTC().Format("20060102T150405Z"), "SnappyMail-"+s.Assets.Version)
		if _, err := contacts.SaveContact(db, uid, 0, jc, ""); err == nil {
			count++
		}
	}
	if count == 0 {
		writeUploadContactsResult(w, false)
		return
	}
	writeUploadContactsResult(w, count)
}

func writeUploadContactsResult(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"Result": result, "ExceptionCode": 0, "Action": "UploadContacts", "epoch": time.Now().Unix(),
	})
}

// --- Raw export (?/Raw/&q[]=/0/ContactsVcf | ContactsCsv) ---

func (s *Server) exportContacts(w http.ResponseWriter, r *http.Request, acc *Account, kind string) {
	if !s.contactsEnabled() {
		http.Error(w, "contacts disabled", http.StatusNotFound)
		return
	}
	db, uid, err := s.openContacts(acc)
	if err != nil {
		http.Error(w, "contacts db", http.StatusNotFound)
		return
	}
	list := contacts.AllForExport(db, uid)

	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Accept-Ranges", "none")
	w.Header().Set("Content-Transfer-Encoding", "binary")

	if kind == "csv" {
		var b bytes.Buffer
		cards := make([]*contacts.JCard, 0, len(list))
		for _, ct := range list {
			if ct.Parsed != nil {
				cards = append(cards, ct.Parsed)
			}
		}
		if err := contacts.WriteCsvExport(&b, cards); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=UTF-8")
		w.Header().Set("Content-Disposition", `attachment; filename="contacts.csv"`)
		w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
		w.Write(b.Bytes())
		return
	}

	var b bytes.Buffer
	for _, ct := range list {
		if ct.Parsed != nil {
			b.WriteString(contacts.SerializeVCard(ct.Parsed))
		}
	}
	w.Header().Set("Content-Type", "text/x-vcard; charset=UTF-8")
	w.Header().Set("Content-Disposition", `attachment; filename="contacts.vcf"`)
	w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	w.Write(b.Bytes())
}

// --- helpers ---

func (s *Server) openContacts(acc *Account) (*sql.DB, int64, error) {
	path := s.contactsDBPath(acc)
	db, err := contacts.Open(path)
	if err != nil {
		return nil, 0, err
	}
	userID, err := contacts.UserID(db, acc.Email)
	if err != nil {
		return nil, 0, err
	}
	return db, userID, nil
}

// toRawJSON re-marshals a decoded JSON value (the frontend may send jCard as a
// nested object rather than a string).
func toRawJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// incFrecAfterSend — Messages.php IncFrec hook (To recipients only).
func (s *Server) incFrecAfterSend(acc *Account, to []string) {
	if !s.contactsEnabled() || len(to) == 0 {
		return
	}
	db, uid, err := s.openContacts(acc)
	if err != nil {
		return
	}
	settings := s.loadSettingsDir(acc.StoreDir, "settings")
	autosave := s.Cfg.Defaults["contacts_autosave"] != "Off"
	if v, ok := settings["ContactsAutosave"]; ok {
		autosave = v == true || v == "1" || v == "On" || v == "true"
	}
	contacts.IncFrec(db, uid, to, autosave)
}
