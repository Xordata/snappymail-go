package api

// Folder extension actions ported from PHP Actions/Folders.php:
// DoFolderSettings, DoFolderCheckable, DoFolderSetMetadata, DoFolderACL,
// DoFolderSetACL, DoFolderDeleteACL.
//
// maddy capability reality (verified live): no METADATA, no ACL — PHP's
// MailSo gates (hasCapability checks in Metadata.php / ACL.php) make those
// calls silent no-ops on this server, so the Go port mirrors the no-op
// behavior and the success responses.

import (
	"encoding/json"
	"strings"
)

// checkableFoldersList reads settings_local CheckableFolder (PHP stores it
// as a JSON-encoded string via SetConf/json_encode).
func (s *Server) checkableFoldersList(acc *Account) []string {
	sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
	raw, _ := sl["CheckableFolder"].(string)
	var list []string
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &list)
	}
	if list == nil {
		list = []string{}
	}
	return list
}

// setFolderCheckable — PHP SetFolderCheckable.
func (s *Server) setFolderCheckable(acc *Account, folder string, on bool) bool {
	list := s.checkableFoldersList(acc)
	out := make([]string, 0, len(list)+1)
	seen := map[string]bool{}
	add := func(f string) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	for _, f := range list {
		if f == folder && !on {
			continue
		}
		add(f)
	}
	if on {
		add(folder)
	}
	sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
	b, _ := json.Marshal(out)
	sl["CheckableFolder"] = string(b)
	return s.saveSettingsDir(acc.LocalDir, "settings_local", sl) == nil
}

// DoFolderCheckable — toggle folder in CheckableFolder list (Result: bool).
func (s *Server) DoFolderCheckable(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	return s.setFolderCheckable(acc, c.paramStr("folder"), paramBool(c.P, "checkable")), nil
}

// DoFolderSetMetadata — PHP gates on METADATA capability; maddy has none,
// so the IMAP call is skipped and true is returned (parity).
func (s *Server) DoFolderSetMetadata(c *Ctx) (any, error) {
	if _, err := c.requireAccount(); err != nil {
		return nil, err
	}
	// if cl.HasCap("METADATA") { SETMETADATA } — not supported by go-imap/maddy
	return true, nil
}

// DoFolderSettings — combined subscribe + checkable + kolab metadata
// (subscribe errors ignored in PHP; kolab needs METADATA → inert here).
func (s *Server) DoFolderSettings(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	if cl, _, derr := s.dialAccount(acc); derr == nil {
		_ = cl.Subscribe(folder, paramBool(c.P, "subscribe")) // PHP ignores failures
		cl.Close()
	}
	s.setFolderCheckable(acc, folder, paramBool(c.P, "checkable"))
	return true, nil
}

// DoFolderACL — MYRIGHTS + GETACL. Without the ACL capability PHP returns a
// single self-entry with empty rights (mine=true); GETACL is never issued.
func (s *Server) DoFolderACL(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	if _, _, derr := s.dialAccount(acc); derr != nil {
		return nil, derr
	}
	identifier := acc.ImapLogin
	if identifier == "" {
		if dom := s.Domains.Resolve(acc.Email); dom != nil {
			identifier = imapLoginName(acc.Email, s.applyHostOverride(dom.IMAP))
		} else {
			identifier = acc.Email
		}
	}
	// maddy: no ACL capability → PHP FolderGetACL yields only the MYRIGHTS
	// self-entry with empty rights. go-imap has no ACL commands anyway.
	coll := []any{map[string]any{
		"@Object":    "Object/FolderACLRights",
		"identifier": identifier,
		"rights":     "",
		"mine":       true,
	}}
	return map[string]any{"@Object": "Collection/FolderACL", "@Collection": coll}, nil
}

// DoFolderSetACL — no ACL capability on maddy → PHP no-ops; true parity.
func (s *Server) DoFolderSetACL(c *Ctx) (any, error) {
	if _, err := c.requireAccount(); err != nil {
		return nil, err
	}
	return true, nil
}

// DoFolderDeleteACL — same no-op parity as DoFolderSetACL.
func (s *Server) DoFolderDeleteACL(c *Ctx) (any, error) {
	if _, err := c.requireAccount(); err != nil {
		return nil, err
	}
	return true, nil
}

// migrateCheckableOnRename — PHP DoFolderRename CheckableFolder migration:
// entries under the old name are re-rooted to the new name.
func (s *Server) migrateCheckableOnRename(acc *Account, oldName, newName, delimiter string, makeCheckable bool) {
	list := s.checkableFoldersList(acc)
	out := make([]string, 0, len(list)+1)
	seen := map[string]bool{}
	add := func(f string) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	prefix := oldName + delimiter
	for _, f := range list {
		if strings.HasPrefix(f+delimiter, prefix) {
			if f != oldName {
				add(newName + delimiter + strings.TrimPrefix(f, prefix))
			}
			continue
		}
		add(f)
	}
	if makeCheckable {
		add(newName)
	}
	sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
	b, _ := json.Marshal(out)
	sl["CheckableFolder"] = string(b)
	_ = s.saveSettingsDir(acc.LocalDir, "settings_local", sl)
}
