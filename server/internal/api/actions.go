package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
)

// registerActions wires the action handlers. Phase 0/1 set.
func (s *Server) registerActions() {
	s.Register("Ping", func(c *Ctx) (any, error) { return "Pong", nil })
	s.Register("Version", func(c *Ctx) (any, error) { return true, nil })
	s.Register("AppDelayStart", func(c *Ctx) (any, error) { return true, nil })
	s.Register("Logout", s.DoLogout)
	s.Register("Login", s.DoLogin)
	s.Register("SettingsUpdate", s.DoSettingsUpdate)
	s.Register("Folders", s.DoFolders)
	s.Register("FolderCreate", s.DoFolderCreate)
	s.Register("FolderDelete", s.DoFolderDelete)
	s.Register("FolderRename", s.DoFolderRename)
	s.Register("FolderSubscribe", s.DoFolderSubscribe)
	s.Register("FolderClear", s.DoFolderClear)
	s.Register("FolderInformation", s.DoFolderInformation)
	s.Register("FolderInformationMultiply", s.DoFolderInformationMultiply)
	s.Register("FolderSettings", s.DoFolderSettings)
	s.Register("FolderCheckable", s.DoFolderCheckable)
	s.Register("FolderSetMetadata", s.DoFolderSetMetadata)
	s.Register("FolderACL", s.DoFolderACL)
	s.Register("FolderSetACL", s.DoFolderSetACL)
	s.Register("FolderDeleteACL", s.DoFolderDeleteACL)
	s.Register("AccountsAndIdentities", s.DoAccountsAndIdentities)
	s.Register("AccountsAndIdentitiesSortOrder", s.DoAccountsAndIdentitiesSortOrder)
	s.Register("AccountSetup", s.DoAccountSetup)
	s.Register("AccountSwitch", s.DoAccountSwitch)
	s.Register("AccountDelete", s.DoAccountDelete)
	s.Register("AccountUnread", s.DoAccountUnread)
	s.Register("ResealCryptKey", s.DoResealCryptKey)
	s.Register("IdentityUpdate", s.DoIdentityUpdate)
	s.Register("IdentityDelete", s.DoIdentityDelete)
	s.Register("AttachmentsActions", s.DoAttachmentsActions)
	s.Register("PluginChangePassword", s.DoPluginChangePassword)
	s.Register("FiltersList", s.DoFiltersList)
	s.Register("FiltersSave", s.DoFiltersSave)
	s.Register("SMimeGetCertificates", s.DoSMimeGetCertificates)
	s.Register("SMimeCreateCertificate", s.DoSMimeCreateCertificate)
	s.Register("SMimeExportPrivateKey", s.DoSMimeExportPrivateKey)
	s.Register("SMimeImportCertificate", s.DoSMimeImportCertificate)
	s.Register("SMimeDecryptMessage", s.DoSMimeDecryptMessage)
	s.Register("SMimeVerifyMessage", s.DoSMimeVerifyMessage)
	s.Register("GetPGPKeys", s.DoGetPGPKeys)
	// 3.3.1 frontend renamed the keyring fetches (PHP get* methods, identical bodies)
	s.Register("PGPKeys", s.DoGetPGPKeys)
	s.Register("StoredPGPKeys", s.DoGetStoredPGPKeys)
	s.Register("GnupgKeys", s.DoGnupgGetKeys)
	s.Register("SMimeCertificates", s.DoSMimeGetCertificates)
	s.Register("GetStoredPGPKeys", s.DoGetStoredPGPKeys)
	s.Register("StorePGPKey", s.DoStorePGPKey)
	s.Register("DeletePGPKey", s.DoDeletePGPKey)
	s.Register("PgpSearchKey", s.DoPgpSearchKey)
	s.Register("PgpImportKey", s.DoPgpImportKey)
	s.Register("PgpStoreKeyPair", s.DoPgpStoreKeyPair)
	s.Register("PgpVerifyMessage", s.DoPgpVerifyMessage)
	s.Register("GnupgGetKeys", s.DoGnupgGetKeys)
	s.Register("GnupgDeleteKey", s.DoGnupgDeleteKey)
	s.Register("GnupgExportKey", s.DoGnupgExportKey)
	s.Register("GnupgDecrypt", s.DoGnupgDecrypt)
	s.Register("SystemFoldersUpdate", s.DoSystemFoldersUpdate)
	s.Register("MessageList", s.DoMessageList)
	s.Register("Message", s.DoMessage)
	s.Register("MessageSetSeen", s.DoMessageSetSeen)
	s.Register("MessageSetKeyword", s.DoMessageSetKeyword)
	s.Register("MessageSetSeenToAll", s.DoMessageSetSeenToAll)
	s.Register("MessageUploadAttachments", s.DoMessageUploadAttachments)
	s.Register("FolderAppend", s.DoFolderAppend)
	s.Register("ClearUserBackground", s.DoClearUserBackground)
	s.Register("SendReadReceiptMessage", s.DoSendReadReceiptMessage)
	s.Register("MessageSetFlagged", s.DoMessageSetFlagged)
	s.Register("MessageSetDeleted", s.DoMessageSetDeleted)
	s.Register("MessageDelete", s.DoMessageDelete)
	s.Register("MessageMove", s.DoMessageMove)
	s.Register("MessageUnsubscribe", s.DoMessageUnsubscribe)
	s.Register("MessageCopy", s.DoMessageCopy)
	s.Register("SendMessage", s.DoSendMessage)
	s.Register("SaveMessage", s.DoSaveMessage)
	s.Register("Quota", s.DoQuota)
	s.registerContactsActions()
}

// DoLogout clears the session and cookies.
// PHP parity: logout MUST also revoke sign-me — otherwise trySignMe in
// AppData immediately re-authenticates the user (found on VPS stand 2026-12-03).
func (s *Server) DoLogout(c *Ctx) (any, error) {
	if sess := s.sessions.FromRequest(c.R); sess != nil {
		s.sessions.Delete(sess.ID)
		if sess.Email != "" {
			// revoke every stored sign-me token for this user
			_ = os.RemoveAll(filepath.Dir(s.signMeFile(sess.Domain, sess.Login, "_")))
		}
	}
	SetCookie(c.W, "smaccount", "0", -1, s.Cfg.CookieSameSite, s.cookieSecure(c.R))
	SetCookie(c.W, signMeCookie, "0", -1, s.Cfg.CookieSameSite, s.cookieSecure(c.R))
	return true, nil
}

// handleAppData returns bootstrap data directly (no envelope).
func (s *Server) handleAppData(w http.ResponseWriter, r *http.Request, admin bool) {
	sess := s.sessions.FromRequest(r)
	if sess == nil && !admin {
		sess = s.trySignMe(w, r) // "remember me" auto-login
	}
	if sess == nil {
		sess = s.ensureSession(w, r)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	res := s.AppData(sess, r, admin, admin && s.isAdmin(r))
	// PHP consumes the one-shot mailto: cookie in the authenticated appdata
	if !admin && sess.Email != "" {
		if mte := s.mailToEmail(w, r); mte != "" {
			res["mailToEmail"] = mte
		}
	}
	_ = json.NewEncoder(w).Encode(res)
}

// handleCss serves theme css: ?/Css/0/User/-/<theme>/-/<ts>/Hash/-/Json/
// (ServiceActions::ServiceCss). With trailing Json segment returns [theme, css] JSON.
func (s *Server) handleCss(w http.ResponseWriter, r *http.Request, segs []string) {
	theme := ""
	if len(segs) > 4 {
		theme = segs[4]
	}
	bJson := len(segs) > 9 && segs[9] == "Json"
	// PHP ValidateTheme fallback
	if !s.Assets.HasTheme(theme) {
		theme = s.Cfg.Theme
		if !s.Assets.HasTheme(theme) {
			theme = "Default"
		}
	}
	css := s.Assets.ThemeCSS(webPathFor(r), theme)
	if bJson {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		_ = json.NewEncoder(w).Encode([]any{theme, css})
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Write([]byte(css))
}

// handleRaw serves message parts (implemented in raw.go).
func (s *Server) handleRaw(w http.ResponseWriter, r *http.Request, segs []string) {
	s.RawDispatch(w, r, segs)
}
