package api

import (
	"fmt"
	"strings"

	"smgo/internal/imapx"
)

// lsubSet opens a short-lived IMAP session and returns the subscribed folder set.
func (s *Server) lsubSet(a *Account) (map[string]bool, error) {
	dom := s.Domains.Resolve(a.Email)
	if dom == nil {
		return nil, fmt.Errorf("domain not found")
	}
	imapConn := s.applyHostOverride(dom.IMAP)
	login := a.ImapLogin
	if login == "" {
		login = imapLoginName(a.Email, imapConn)
	}
	return imapx.LSUBSubscribed(imapConn, login, a.Password, s.Cfg.VerifyCertificate)
}

func folderJSON(f *imapx.Folder) map[string]any {
	attrs := f.Attributes
	if attrs == nil {
		attrs = []string{}
	}
	var total, unread any
	if f.Total != nil {
		total = *f.Total
	}
	if f.Unread != nil {
		unread = *f.Unread
	}
	return map[string]any{
		"@Object":     "Object/Folder",
		"name":        f.Name,
		"fullName":    f.FullName,
		"delimiter":   f.Delimiter,
		"attributes":  attrs,
		"metadata":    []any{},
		"uidNext":     f.UIDNext,
		"totalEmails": total,
		"unreadEmails": unread,
		"id":          nil,
		"size":        nil,
		"role":        f.Role,
	}
}

// DoFolders returns the folder collection with statuses and capabilities.
func (s *Server) DoFolders(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()

	folders, err := cl.List()
	if err != nil {
		return nil, &APIError{NotifUnknownError, "LIST failed: " + err.Error()}
	}
	// PHP parity (MailClient::FolderList): without LIST-EXTENDED the subscribe
	// state comes from LSUB; MailSo setSubscribed() appends lowercase '\subscribed'.
	// If LSUB itself fails, PHP marks every folder as subscribed.
	if !cl.HasCap("LIST-EXTENDED") {
		subs, subErr := s.lsubSet(acc)
		for _, f := range folders {
			if subErr == nil && !subs[f.FullName] {
				continue
			}
			f.Subscribed = true
			f.Attributes = append(f.Attributes, `\subscribed`)
		}
	}
	checkableSet := map[string]bool{}
	for _, f := range s.checkableFoldersList(acc) {
		checkableSet[f] = true
	}
	coll := make([]any, 0, len(folders))
	for _, f := range folders {
		j := folderJSON(f)
		// PHP responseObject: every Folder jsonSerialize gets 'checkable'
		j["checkable"] = checkableSet[f.FullName]
		coll = append(coll, j)
	}

	var quotaUsage, quotaLimit any
	if used, limit, err := cl.QuotaRoot("INBOX"); err == nil && (used > 0 || limit > 0) {
		quotaUsage = used * 1024
		quotaLimit = limit * 1024
	}

	return map[string]any{
		"@Object":      "Collection/FolderCollection",
		"@Collection":  coll,
		"quotaUsage":   quotaUsage,
		"quotaLimit":   quotaLimit,
		"namespace":    "",
		"namespaces":   nil,
		"capabilities": cl.Capabilities(),
	}, nil
}

func (s *Server) DoFolderCreate(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	name := c.paramStr("folder")
	parent := c.paramStr("parent")
	if parent != "" {
		name = parent + "/" + name
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if err := cl.CreateFolder(name, c.paramInt("subscribe", 1) != 0); err != nil {
		return nil, &APIError{NotifCantCreateFolder, err.Error()}
	}
	// PHP: MailClient::FolderCreate returns the Folder from FolderStatusList;
	// frontend does FolderModel.reviveFromJson(data.Result) and pushes it into the list.
	short := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		short = name[i+1:]
	}
	f := &imapx.Folder{Name: short, FullName: name, Delimiter: "/"}
	if st, err := cl.Status(name); err == nil {
		f.Total = &st.Total
		f.Unread = &st.Unseen
		f.UIDNext = st.UIDNext
	}
	if strings.EqualFold(short, "INBOX") {
		f.Role = "inbox"
	}
	return folderJSON(f), nil
}

func (s *Server) DoFolderDelete(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if err := cl.DeleteFolder(c.paramStr("folder")); err != nil {
		return nil, &APIError{NotifCantDeleteFolder, err.Error()}
	}
	return true, nil
}

func (s *Server) DoFolderRename(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	oldName := c.paramStr("oldName")
	newName := c.paramStr("newName")
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	// PHP: FolderHierarchyDelimiter(oldName) for the checkable migration
	delimiter := "/"
	if folders, lerr := cl.List(); lerr == nil {
		for _, f := range folders {
			if f.FullName == oldName && f.Delimiter != "" {
				delimiter = f.Delimiter
				break
			}
		}
	}
	if err := cl.RenameFolder(oldName, newName); err != nil {
		return nil, &APIError{NotifCantRenameFolder, err.Error()}
	}
	// PHP parity: subscribe(new) if param, else unsubscribe(new); errors ignored
	_ = cl.Subscribe(newName, paramBool(c.P, "subscribe"))
	s.migrateCheckableOnRename(acc, oldName, newName, delimiter, paramBool(c.P, "checkable"))
	// kolab metadata: METADATA capability required — maddy none (inert)
	return true, nil
}

func (s *Server) DoFolderSubscribe(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if err := cl.Subscribe(c.paramStr("folder"), c.paramInt("subscribe", 1) != 0); err != nil {
		return nil, &APIError{NotifCantCreateFolder, err.Error()}
	}
	return true, nil
}

func (s *Server) DoFolderClear(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if err := cl.Clear(c.paramStr("folder")); err != nil {
		return nil, &APIError{NotifCantDeleteFolder, err.Error()}
	}
	return true, nil
}

func (s *Server) DoFolderInformation(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	st, err := cl.Status(c.paramStr("folder"))
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return folderInformationJSON(c.paramStr("folder"), st), nil
}

// DoSystemFoldersUpdate stores Sent/Drafts/Junk/Trash/Archive in settings_local.
func (s *Server) DoSystemFoldersUpdate(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
	for p, k := range map[string]string{"sent": "SentFolder", "drafts": "DraftsFolder", "junk": "JunkFolder", "trash": "TrashFolder", "archive": "ArchiveFolder"} {
		if v, ok := c.P[p]; ok {
			sl[k] = v
		}
	}
	if err := s.saveSettingsDir(acc.LocalDir, "settings_local", sl); err != nil {
		return nil, err
	}
	return true, nil
}

// DoQuota returns [quotaRoot, used, systemTotal, userTotal, userUsed] like MailSo.
func (s *Server) DoQuota(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	used, limit, err := cl.QuotaRoot("INBOX")
	if err != nil || (used == 0 && limit == 0) {
		return nil, nil
	}
	return []any{"", used * 1024, limit * 1024, limit * 1024, used * 1024}, nil
}
