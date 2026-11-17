package api

import (
	"net/http"
	"strings"
)

// Account is the authenticated user context for one request. It may be the
// main account or the currently switched AdditionalAccount.
type Account struct {
	Email    string
	Login    string // storage user name (local part of Email)
	Name     string
	Password string
	Domain   string
	Session  *Session

	// Multi-account support (PHP Model/Account + AdditionalAccount)
	ImapLogin    string // actual IMAP login (PHP sImapUser); "" = compute from domain
	SmtpLogin    string // actual SMTP login for additional accounts
	IsAdditional bool
	MainEmail    string // main account email ("" when this IS the main account)
	StoreDir     string // non-local storage dir (settings, additionalaccounts, .cryptkey, files)
	LocalDir     string // local storage dir (settings_local, identities)
	Hash         string // accountHash (Account::Hash)
}

func localPart(email string) string {
	if i := strings.Index(email, "@"); i > 0 {
		return email[:i]
	}
	return email
}

func domainPart(email string) string {
	if i := strings.Index(email, "@"); i > 0 {
		return email[i+1:]
	}
	return ""
}

// accHashRaw mirrors Account::Hash = sha1(email . APP_SALT . imapUser).
func accHashRaw(email, imapUser, salt string) string {
	return accountHash(email, imapUser, salt)
}

func (a *Account) mainEmail() string {
	if a.MainEmail != "" {
		return a.MainEmail
	}
	return a.Email
}

// mainAccount builds the Account for the session's main (login) account.
func (s *Server) mainAccount(sess *Session) *Account {
	if sess == nil || sess.Email == "" {
		return nil
	}
	userDir := s.Cfg.UserDir(sess.Domain, sess.Login)
	a := &Account{
		Email:    sess.Email,
		Login:    sess.Login,
		Name:     sess.Name,
		Password: sess.Password,
		Domain:   sess.Domain,
		Session:  sess,
		StoreDir: userDir,
		LocalDir: userDir,
	}
	imapUser := sess.Login
	if dom := s.Domains.Resolve(sess.Email); dom != nil {
		imapUser = imapLoginName(sess.Email, dom.IMAP)
	}
	a.ImapLogin = imapUser
	a.Hash = accHashRaw(a.Email, imapUser, s.Cfg.Salt)
	return a
}

// AccountFor resolves the current account of a session: the additional account
// selected via AccountSwitch, else the main account. A broken additional
// selection self-heals back to main; a cryptkey failure propagates (111) so
// the frontend can run the ResealCryptKey prompt.
func (s *Server) AccountFor(sess *Session) (*Account, error) {
	if sess == nil || sess.Email == "" {
		return nil, nil
	}
	main := s.mainAccount(sess)
	if sess.Current == "" || sess.Current == main.Email {
		return main, nil
	}
	acc, err := s.resolveAdditional(main, sess.Current)
	if err != nil {
		if ae, ok := err.(*APIError); ok && ae.Code == NotifCryptKeyError {
			return nil, err
		}
		sess.Current = ""
		return main, nil
	}
	return acc, nil
}

// AccountFromRequest resolves the logged-in account (nil when anonymous).
// Best-effort: falls back to the main account on resolution errors.
func (s *Server) AccountFromRequest(r *http.Request) *Account {
	sess := s.sessions.FromRequest(r)
	if sess == nil || sess.Email == "" {
		return nil
	}
	acc, err := s.AccountFor(sess)
	if err != nil {
		sess.Current = ""
		return s.mainAccount(sess)
	}
	return acc
}

// requireAccount returns the account or ErrNoAuth.
func (c *Ctx) requireAccount() (*Account, error) {
	if c.Acc == nil {
		return nil, &APIError{NotifAuthError, "Access denied"}
	}
	return c.Acc, nil
}
