package api

import (
	"fmt"
	"strings"
	"time"

	"smgo/internal/config"
	"smgo/internal/imapx"
)

// imapLoginName computes the IMAP login from the email per domain flags.
func imapLoginName(email string, conn config.Conn) string {
	login := email
	if conn.ShortLogin {
		if i := strings.Index(login, "@"); i > 0 {
			login = login[:i]
		}
	}
	if conn.LowerLogin {
		login = strings.ToLower(login)
	}
	if conn.StripLogin != "" {
		login = strings.ReplaceAll(login, conn.StripLogin, "")
	}
	return login
}

// applyHostOverride rewrites "localhost" hosts for local testing.
func (s *Server) applyHostOverride(conn config.Conn) config.Conn {
	if s.HostOverride != "" && conn.Host == "localhost" {
		conn.Host = s.HostOverride
	}
	return conn
}

// dialAccount opens an IMAP connection for the account.
func (s *Server) dialAccount(a *Account) (*imapx.Client, *config.Domain, error) {
	dom := s.Domains.Resolve(a.Email)
	if dom == nil {
		return nil, nil, &APIError{NotifDomainNotAllowed, "Domain not allowed"}
	}
	imapConn := s.applyHostOverride(dom.IMAP)
	login := a.ImapLogin
	if login == "" {
		login = imapLoginName(a.Email, imapConn)
	}
	cl, err := imapx.Dial(imapConn, login, a.Password, s.Cfg.VerifyCertificate)
	if err != nil {
		return nil, dom, &APIError{NotifConnectionError, err.Error()}
	}
	return cl, dom, nil
}

// DoLogin verifies credentials against IMAP and issues the session.
func (s *Server) DoLogin(c *Ctx) (result any, err error) {
	// PHP DoLogin catches any Throwable and calls loginErrorDelay(): sleep
	// until login/fault_delay seconds elapsed since the request started
	// (brute-force pacing).
	start := time.Now()
	defer func() {
		if err != nil && s.Cfg.FaultDelaySec > 0 {
			if d := time.Duration(s.Cfg.FaultDelaySec)*time.Second - time.Since(start); d > 0 {
				time.Sleep(d)
			}
		}
	}()
	email := strings.TrimSpace(c.paramStr("Email"))
	pass := c.paramStr("Password")
	if pass == "" {
		return nil, &APIError{NotifInvalidInput, "Invalid input argument"}
	}
	if !strings.Contains(email, "@") {
		d := s.Cfg.DefaultDomain
		if d == "" || strings.EqualFold(d, "HTTP_HOST") || strings.EqualFold(d, "SERVER_NAME") {
			h := c.R.Host
			if i := strings.Index(h, ":"); i > 0 {
				h = h[:i]
			}
			d = h
		}
		email = email + "@" + d
	}

	dom := s.Domains.Resolve(email)
	if dom == nil {
		return nil, &APIError{NotifDomainNotAllowed, "Domain not allowed"}
	}

	imapConn := s.applyHostOverride(dom.IMAP)
	cl, err := imapx.Dial(imapConn, imapLoginName(email, imapConn), pass, s.Cfg.VerifyCertificate)
	if err != nil {
		return nil, &APIError{NotifAuthError, "Cannot connect to IMAP server: " + err.Error()}
	}
	cl.Close()

	sess := s.ensureSession(c.W, c.R)
	sess.Email = email
	sess.Domain = email[strings.Index(email, "@")+1:]
	sess.Login = email[:strings.Index(email, "@")]
	sess.Name = sess.Login
	sess.Password = pass
	sess.Current = "" // PHP LoginProcess: SetAdditionalAuthToken(null)

	if paramBool(c.P, "signMe") {
		s.SetSignMeToken(c.W, c.R, sess)
	}

	// language parameter persists to settings
	if lang := c.paramStr("language"); lang != "" {
		settings := s.loadSettings(sess.Domain, sess.Login, "settings")
		if fmt.Sprint(settings["language"]) != lang {
			settings["language"] = lang
			_ = s.saveSettings(sess.Domain, sess.Login, "settings", settings)
		}
	}

	return s.AppData(sess, c.R, false, false), nil
}

// DoSettingsUpdate applies whitelisted user settings.
func (s *Server) DoSettingsUpdate(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	settings := s.loadSettingsDir(acc.StoreDir, "settings")
	for _, k := range []string{
		"language", "hourCycle", "fontSansSerif", "fontSerif", "fontMono",
		"MessagesPerPage", "Layout", "EditorDefaultType", "ViewMode", "Timezone",
		"PreviewPane", "ListMode", "SignMe", "CachePgpKeys", "AutoRefresh",
		"LoginDisplay", "ViewHTML", "ViewImages", "ViewImagesWhitelist", "ShowImages",
		"RemoveColors", "AllowStyles", "ListInlineAttachments", "CollapseBlockquotes",
		"MaxBlockquotesLevel", "minFontSize", "simpleAttachmentsList", "listGrouped",
		"ContactsAutosave", "messageNewWindow", "markdown", "messageReadAuto",
		"MessageReadDelay", "MsgDefaultAction", "SoundNotification", "NotificationSound",
		"DesktopNotifications", "UseCheckboxesInList", "showNextMessage",
		"AllowDraftAutosave", "AutoLogout", "keyPassForget", "requestReadReceipt",
		"requestDsn", "requireTLS", "pgpSign", "pgpEncrypt", "allowSpellcheck",
		"editorWysiwyg", "Resizer4Width", "Resizer5Width", "Resizer5Height",
	} {
		if v, ok := c.P[k]; ok {
			settings[k] = v
		}
	}
	if err := s.saveSettingsDir(acc.StoreDir, "settings", settings); err != nil {
		return nil, err
	}
	// PHP: Theme is stored in settings_local (validated)
	if v, ok := c.P["Theme"].(string); ok && s.Assets.HasTheme(v) {
		sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
		sl["Theme"] = v
		if err := s.saveSettingsDir(acc.LocalDir, "settings_local", sl); err != nil {
			return nil, err
		}
	}
	return s.AppData(c.Sess, c.R, false, false), nil
}
