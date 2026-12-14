// Package config loads SnappyMail-compatible configuration:
// application.ini, domains/*.json, SALT.php markers from the data dir.
package config

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// App is the parsed application configuration plus data-dir paths.
type App struct {
	DataDir string // _data_/_default_ directory
	Eng     *Engine

	// [webmail]
	Title                 string
	LoadingDescription    string
	Theme                 string
	AllowThemes           bool
	AllowUserBackground   bool
	Language              string
	AllowLanguagesOnSet   bool
	AllowAdditionalAcc    bool
	AllowAdditionalIdent  bool
	MessagesPerPage       int
	MinRefreshInterval    int
	MessageReadDelay      int
	AttachmentSizeLimitMB int64

	// [interface]
	ShowAttachmentThumbnail bool

	// [security]
	TrustedAuthservIDs string
	// ChangePasswordCommand: shell command that sets a new IMAP password.
	// {email} is substituted; the new password is piped via stdin; env
	// SM_EMAIL/SM_USER/SM_DOMAIN are set. Exit 0 = success (smgo extension,
	// PHP ignores unknown keys).
	ChangePasswordCommand string
	AllowAdminPanel bool
	AdminLogin      string
	AdminPassword   string // bcrypt hash
	AdminTotp       string
	EncryptCipher   string
	ForceHTTPS      bool
	Gnupg           bool
	OpenPgp         bool
	CookieSameSite  string

	// [admin_panel]
	AdminPanelKey  string
	AdminPanelHost string

	// [login]
	DefaultDomain      string
	SignMeAuto         string
	FaultDelaySec      int
	DetermineUserLang  bool

	// [capa]
	DangerousActions   bool
	AttachmentsActions bool

	// [ssl]
	VerifyCertificate  bool
	AllowSelfSigned    bool
	SecurityLevel      int

	// [cache]
	CacheEnable bool

	// [plugins]
	PluginsEnable    bool
	PluginsEnabledList string

	// [defaults] — user settings defaults
	Defaults map[string]string

	// [imap]
	Imap map[string]string

	// [labs]
	Labs map[string]string

	// [contacts]
	ContactsEnable bool
	ContactsType   string

	Salt string // APP_SALT from SALT.php
}

// Load reads application.ini and SALT.php from dataDir.
func Load(dataDir string) (*App, error) {
	eng, err := NewEngine(dataDir)
	if err != nil {
		return nil, err
	}
	a := &App{DataDir: dataDir, Eng: eng}
	a.derive()
	if salt, err := LoadSalt(dataDir); err == nil {
		a.Salt = salt
	}
	return a, nil
}

// Reload re-reads application.ini into the engine and re-derives the
// convenience fields (called after admin config saves).
func (a *App) Reload() error {
	if err := a.Eng.Load(); err != nil {
		return err
	}
	a.derive()
	return nil
}

func (a *App) derive() {
	e := a.Eng
	s := func(section, key, def string) string { return e.GetStr(section, key, def) }
	b := func(section, key string, def bool) bool { return e.GetBool(section, key, def) }
	i := func(section, key string, def int) int { return e.GetInt(section, key, def) }

	a.Defaults = engSectionMap(e, "defaults")
	a.Imap = engSectionMap(e, "imap")
	a.Labs = engSectionMap(e, "labs")

	a.Title = s("webmail", "title", "SnappyMail")
	a.LoadingDescription = s("webmail", "loading_description", "")
	a.Theme = s("webmail", "theme", "Default")
	a.AllowThemes = b("webmail", "allow_themes", true)
	a.AllowUserBackground = b("webmail", "allow_user_background", false)
	a.Language = s("webmail", "language", "en")
	a.AllowLanguagesOnSet = b("webmail", "allow_languages_on_settings", true)
	a.AllowAdditionalAcc = b("webmail", "allow_additional_accounts", false)
	a.AllowAdditionalIdent = b("webmail", "allow_additional_identities", false)
	a.MessagesPerPage = i("webmail", "messages_per_page", 20)
	a.MinRefreshInterval = i("webmail", "min_refresh_interval", 5)
	a.MessageReadDelay = i("webmail", "message_read_delay", 5)
	a.AttachmentSizeLimitMB = int64(i("webmail", "attachment_size_limit", 25))

	a.ShowAttachmentThumbnail = b("interface", "show_attachment_thumbnail", true)

	a.AllowAdminPanel = b("security", "allow_admin_panel", true)
	a.TrustedAuthservIDs = s("security", "trusted_authserv_ids", "")
	a.ChangePasswordCommand = s("security", "change_password_command", "")
	a.AdminLogin = s("security", "admin_login", "admin")
	a.AdminPassword = s("security", "admin_password", "")
	a.AdminTotp = s("security", "admin_totp", "")
	a.EncryptCipher = s("security", "encrypt_cipher", "aes-128-cfb8")
	a.ForceHTTPS = b("security", "force_https", false)
	a.Gnupg = b("security", "gnupg", true)
	a.OpenPgp = b("security", "openpgp", true)
	a.CookieSameSite = s("security", "cookie_samesite", "Strict")

	a.AdminPanelKey = s("admin_panel", "key", "admin")
	a.AdminPanelHost = s("admin_panel", "host", "")

	a.DefaultDomain = s("login", "default_domain", "")
	a.SignMeAuto = s("login", "sign_me_auto", "DefaultOff")
	a.FaultDelaySec = i("login", "fault_delay", 1)
	a.DetermineUserLang = b("login", "determine_user_language", true)

	a.DangerousActions = b("capa", "dangerous_actions", true)
	a.AttachmentsActions = b("capa", "attachments_actions", false)

	a.VerifyCertificate = b("ssl", "verify_certificate", true)
	a.AllowSelfSigned = b("ssl", "allow_self_signed", false)
	a.SecurityLevel = i("ssl", "security_level", 1)

	a.CacheEnable = b("cache", "enable", true)
	a.PluginsEnable = b("plugins", "enable", false)
	a.PluginsEnabledList = s("plugins", "enabled_list", "")

	a.ContactsEnable = b("contacts", "enable", false)
	a.ContactsType = s("contacts", "type", "sqlite")
}

// engSectionMap renders a section as map[string]string with PHP-style
// "On"/"Off" for bools (legacy comparisons in the api package rely on it).
func engSectionMap(e *Engine, section string) map[string]string {
	m := make(map[string]string)
	for k, v := range e.SectionMap(section) {
		m[k] = v
	}
	return m
}

// LoadSalt computes APP_SALT exactly like include.php:
// APP_SALT = md5(saltFileContent . "_default_" . saltFileContent),
// where saltFileContent is the trimmed content of SALT.php in the data root.
func LoadSalt(dataDir string) (string, error) {
	var lastErr error
	for _, dir := range []string{dataDir, filepath.Dir(dataDir), filepath.Dir(filepath.Dir(dataDir))} {
		b, err := os.ReadFile(filepath.Join(dir, "SALT.php"))
		if err != nil {
			lastErr = err
			continue
		}
		sSalt := strings.TrimSpace(string(b))
		if sSalt == "" {
			lastErr = fmt.Errorf("empty SALT.php in %s", dir)
			continue
		}
		h := md5.Sum([]byte(sSalt + "_default_" + sSalt))
		return hex.EncodeToString(h[:]), nil
	}
	return "", lastErr
}

// securePathPart mirrors MailSo Base\Utils::SecureFileName (PHP applies it to
// domain, email and storage keys when building storage paths — FileStorage.php).
// GHSA-m3v9-gh63-3jc8 backport (upstream 3.3.1): replaced runs are encoded as
// "#<hex>-" instead of a single "-", so "alice+tag" and "alice-tag" no longer
// collide into one storage directory. Names without special chars are unchanged,
// so existing PHP-written storage stays reachable.
var (
	secureCtrlRe = regexp.MustCompile(`[\pC]+`)
	secureRunRe  = regexp.MustCompile(`[|\\?*<":>+[\]/&]+`)
)

func securePathPart(s string) string {
	s = secureCtrlRe.ReplaceAllString(s, "")
	return secureRunRe.ReplaceAllStringFunc(s, func(m string) string {
		return "#" + hex.EncodeToString([]byte(m)) + "-"
	})
}

// StorageDir returns the user storage root for a domain ("__nobody__" if empty).
func (a *App) StorageDir(domain string) string {
	if domain == "" {
		domain = "__nobody__"
	}
	return filepath.Join(a.DataDir, "storage", securePathPart(domain))
}

// UserDir returns per-user storage dir.
func (a *App) UserDir(domain, user string) string {
	return filepath.Join(a.StorageDir(domain), securePathPart(user))
}
