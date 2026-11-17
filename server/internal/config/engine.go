package config

// Config engine: faithful port of RainLoop\Config\AbstractConfig +
// Application::defaultValues(). Each parameter is stored as
// [value, description?, options?] exactly like PHP jsonSerialize() emits.
// Save() regenerates application.ini byte-compatible with PHP (comments
// from descriptions, bool as On/Off, strings quoted).

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/ini.v1"
)

// Param is one configuration parameter ([0]=value, [1]=desc, [2]=options).
type Param struct {
	Value any    // string | bool | int | float64
	Meta  []any  // remaining serialized slots: desc, options
}

func (p *Param) json() []any {
	out := make([]any, 0, 1+len(p.Meta))
	out = append(out, p.Value)
	out = append(out, p.Meta...)
	return out
}

// Engine holds the full ordered configuration.
type Engine struct {
	mu       sync.RWMutex
	file     string
	header   string
	sections []string                        // ordered section names
	keys     map[string][]string             // ordered keys per section
	data     map[string]map[string]*Param    // section -> key -> param
}

type pdef struct {
	value any
	desc  string
	hasD  bool
	opts  []any
}

type sdef struct {
	name string
	keys []kdef
}
type kdef struct {
	name string
	p    pdef
}

func s(v string, desc ...string) pdef {
	d := pdef{value: v}
	if len(desc) > 0 {
		d.desc, d.hasD = desc[0], true
	}
	return d
}
func b(v bool, desc ...string) pdef {
	d := pdef{value: v}
	if len(desc) > 0 {
		d.desc, d.hasD = desc[0], true
	}
	return d
}
func i(v int, desc ...string) pdef {
	d := pdef{value: v}
	if len(desc) > 0 {
		d.desc, d.hasD = desc[0], true
	}
	return d
}
func f(v float64, desc ...string) pdef {
	d := pdef{value: v}
	if len(desc) > 0 {
		d.desc, d.hasD = desc[0], true
	}
	return d
}

// defaultValues mirrors RainLoop\Config\Application::defaultValues()
// (section and key order preserved — Save() writes in this order).
func defaultValues(dataDir string) []sdef {
	sqliteGlobal := false
	if _, err := os.Stat(filepath.Join(dataDir, "AddressBook.sqlite")); err == nil {
		sqliteGlobal = true
	}
	return []sdef{
		{"webmail", []kdef{
			{"title", s("SnappyMail Webmail", "Text displayed as page title")},
			{"loading_description", s("SnappyMail", "Text displayed on startup")},
			{"favicon_url", s("")},
			{"app_path", s("")},
			{"theme", s("Default", "Theme used by default")},
			{"allow_themes", b(true, "Allow theme selection on settings screen")},
			{"allow_user_background", b(false)},
			{"language", s("en", "Language used by default")},
			{"allow_languages_on_settings", b(true, "Allow language selection on settings screen")},
			{"allow_additional_accounts", b(true)},
			{"allow_additional_identities", b(true)},
			{"popup_identity", b(true, "When identity is not set yet, open identity popup after login")},
			{"messages_per_page", i(20, "Number of messages displayed on page by default")},
			{"message_read_delay", i(5, "Mark message read after N seconds")},
			{"min_refresh_interval", i(5, "Minimal check for new messages interval in minutes")},
			{"attachment_size_limit", i(25, "File size limit (MB) for file upload on compose screen\n0 for unlimited.")},
			{"compress_output", b(false, "brotli or gzip compress the output.\nWarning: only enable when server does not do this, else double compression errors occur")},
		}},
		{"interface", []kdef{
			{"show_attachment_thumbnail", b(true)},
		}},
		{"contacts", []kdef{
			{"enable", b(false, "Enable contacts")},
			{"allow_sync", b(false)},
			{"sync_interval", i(20)},
			{"type", s("sqlite")},
			{"pdo_dsn", s("host=127.0.0.1;port=3306;dbname=snappymail")},
			{"pdo_user", s("root")},
			{"pdo_password", s("")},
			{"mysql_ssl_ca", s("", "PEM format certificate")},
			{"mysql_ssl_verify", b(true)},
			{"mysql_ssl_ciphers", s("", "HIGH")},
			{"sqlite_global", b(sqliteGlobal)},
			{"suggestions_limit", i(20)},
		}},
		{"security", []kdef{
			{"custom_server_signature", s("SnappyMail")},
			{"x_xss_protection_header", s("1; mode=block")},
			{"gnupg", b(true)},
			{"openpgp", b(true)},
			{"auto_verify_signatures", b(false)},
			{"trusted_authserv_ids", s("", "Which servers' DKIM, SPF and DMARC results to believe,\nby authserv-id (the first field of an Authentication-Results header), separated by\nspaces or commas. A sender can add that header itself, so a result not tied to a\nserver that handled the message says nothing.\nEmpty: the authserv-id of the topmost header is taken as the local one. That covers\nthe usual case, but a server which adds no results of its own leaves the sender's\nheader as the topmost, so name your own id here if these results are shown.")},
			{"allow_admin_panel", b(true, "Access settings")},
			{"admin_login", s("admin", "Login and password for web admin panel")},
			{"admin_password", s("")},
			{"admin_totp", s("")},
			{"insecure_cryptkey", b(false, "Use email address instead of login password for encrypting sensitive data (like account passwords)")},
			{"force_https", b(false)},
			{"hide_x_mailer_header", b(true)},
			{"max_sys_getloadavg", f(0.0, "https://en.m.wikipedia.org/wiki/Load_(computing)")},
			{"content_security_policy", s("", "For example to allow all images use \"img-src https:\". More info at https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/Content-Security-Policy#directives")},
			{"csp_report", b(false, "Report CSP errors to PHP and/or SnappyMail Log")},
			{"encrypt_cipher", s("aes-256-cbc-hmac-sha1", "A valid cipher method from https://php.net/openssl_get_cipher_methods")},
			{"cookie_samesite", s("Strict", "Strict, Lax or None")},
			{"secfetch_allow", s("", "Additional allowed Sec-Fetch combinations separated by \";\".\nFor example:\n* Allow iframe on same domain in any mode: dest=iframe,site=same-origin\n* Allow navigate to iframe on same domain: mode=navigate,dest=iframe,site=same-origin\n* Allow navigate to iframe on (sub)domain: mode=navigate,dest=iframe,site=same-site\n* Allow navigate to iframe from any domain: mode=navigate,dest=iframe,site=cross-site\n\nDefault is \"site=same-origin;site=none\"")},
		}},
		{"admin_panel", []kdef{
			{"host", s("")},
			{"key", s("admin")},
			{"allow_update", b(false)},
			{"language", s("en", "Admin Panel interface language")},
		}},
		{"ssl", []kdef{
			{"verify_certificate", b(true, "Require verification of SSL certificate used.")},
			{"allow_self_signed", b(false, "Allow self-signed certificates. Requires verify_certificate.")},
			{"security_level", i(1, "https://www.openssl.org/docs/man1.1.1/man3/SSL_CTX_set_security_level.html")},
			{"cafile", s("", "Location of Certificate Authority file on local filesystem (/etc/ssl/certs/ca-certificates.crt)")},
			{"capath", s("", "capath must be a correctly hashed certificate directory. (/etc/ssl/certs/)")},
			{"local_cert", s("", "Location of client certificate file (pem format with private key) on local filesystem")},
			{"disable_compression", b(true, "This can help mitigate the CRIME attack vector.")},
		}},
		{"capa", []kdef{
			{"dangerous_actions", b(true, "Allow clear folder and delete messages without moving to trash")},
			{"attachments_actions", b(true, "Allow download attachments as Zip (and optionally others)")},
		}},
		{"login", []kdef{
			{"default_domain", s("", "If someone logs in without \"@domain.tld\", this value will be used\nWhen this value is HTTP_HOST, the $_SERVER[\"HTTP_HOST\"] value is used.\nWhen this value is SERVER_NAME, the $_SERVER[\"SERVER_NAME\"] value is used.\nWhen this value is gethostname, the gethostname() value is used.\n")},
			{"allow_languages_on_login", b(true, "Allow language selection on webmail login screen")},
			{"determine_user_language", b(true, "Detect language from browser header `Accept-Language`")},
			{"determine_user_domain", b(false, "Like default_domain but then HTTP_HOST/SERVER_NAME without www.")},
			{"sign_me_auto", s("DefaultOff", "This option allows webmail to remember the logged in user\nonce they closed the browser window.\n\nValues:\n  \"DefaultOff\" - can be used, disabled by default;\n  \"DefaultOn\"  - can be used, enabled by default;\n  \"Unused\"     - cannot be used")},
			{"fault_delay", i(5, "When login fails, wait N seconds before responding")},
		}},
		{"plugins", []kdef{
			{"enable", b(false, "Enable plugin support")},
			{"enabled_list", s("", "Comma-separated list of enabled plugins")},
		}},
		{"defaults", []kdef{
			{"view_editor_type", s("Html", "Editor mode used by default (Plain, Html)")},
			{"view_layout", i(1, "layout: 0 - no preview, 1 - side preview, 2 - bottom preview")},
			{"view_use_checkboxes", b(true)},
			{"view_show_next_message", b(true, "Show next message when (re)move current message")},
			{"autologout", i(30)},
			{"view_html", b(true)},
			{"show_images", b(false)},
			{"view_images", s("ask", "View external images:\n  \"ask\" - always ask\n  \"match\" - whitelist or ask\n  \"always\" - show always")},
			{"contacts_autosave", b(true)},
			{"mail_list_grouped", b(false)},
			{"mail_use_threads", b(false)},
			{"allow_draft_autosave", b(true)},
			{"mail_reply_same_folder", b(false)},
			{"msg_default_action", i(1, "1 - reply, 2 - reply all")},
			{"collapse_blockquotes", b(true)},
			{"allow_spellcheck", b(false)},
		}},
		{"logs", []kdef{
			{"enable", b(false, "Enable logging")},
			{"path", s("", "Path where log files will be stored")},
			{"level", i(4, "Log messages of set RFC 5424 section 6.2.1 Severity level and higher (0 = highest, 7 = lowest).\n0 = Emergency\n1 = Alert\n2 = Critical\n3 = Error\n4 = Warning\n5 = Notice\n6 = Informational\n7 = Debug")},
			{"hide_passwords", b(true, "Required for development purposes only.\nDisabling this option is not recommended.")},
			{"time_zone", s("UTC")},
			{"filename", s("log-{date:Y-m-d}.txt", "Log filename.\nFor security reasons, some characters are removed from filename.\nAllows for pattern-based folder creation (see examples below).\n\nPatterns:\n  {date:Y-m-d}  - Replaced by pattern-based date\n                  Detailed info: http://www.php.net/manual/en/function.date.php\n  {user:email}  - Replaced by user's email address\n                  If user is not logged in, value is set to \"unknown\"\n  {user:login}  - Replaced by user's login (the user part of an email)\n                  If user is not logged in, value is set to \"unknown\"\n  {user:domain} - Replaced by user's domain name (the domain part of an email)\n                  If user is not logged in, value is set to \"unknown\"\n  {user:uid}    - Replaced by user's UID regardless of account currently used\n\n  {user:ip}\n  {request:ip}  - Replaced by user's IP address\n\nOthers:\n  {imap:login} {imap:host} {imap:port}\n  {smtp:login} {smtp:host} {smtp:port}\n\nExamples:\n  filename = \"log-{date:Y-m-d}.txt\"\n  filename = \"{date:Y-m-d}/{user:domain}/{user:email}_{user:uid}.log\"\n  filename = \"{user:email}-{date:Y-m-d}.txt\"\n  filename = \"syslog\"\n  filename = \"stderr\"")},
			{"auth_logging", b(false, "Enable auth logging in a separate file (for fail2ban)")},
			{"auth_logging_filename", s("fail2ban/auth-{date:Y-m-d}.txt")},
			{"auth_logging_format", s("[{date:Y-m-d H:i:s}] Auth failed: ip={request:ip} user={imap:login} host={imap:host} port={imap:port}")},
			{"auth_syslog", b(false, "Enable auth logging to syslog for fail2ban")},
			{"syslog_ident", s("snappymail", "Name this instance reports to syslog and authpriv.\nSet it per instance when more than one runs on a host, otherwise their entries are\nindistinguishable. Also the name a fail2ban filter matches on.")},
			{"json_response_write_limit", i(300)},
		}},
		{"debug", []kdef{
			{"enable", b(false, "Special option required for development purposes")},
			{"javascript", b(false)},
			{"css", b(false)},
		}},
		{"cache", []kdef{
			{"enable", b(true, "The section controls caching of the entire application.\n\nEnables caching in the system")},
			{"path", s("", "Path where cache files will be stored")},
			{"index", s("v1", "Additional caching key. If changed, cache is purged")},
			{"fast_cache_index", s("v1", "Additional caching key. If changed, fast cache is purged")},
			{"http", b(true, "Browser-level cache. If enabled, caching is maintainted without using files")},
			{"http_expires", i(3600, "Browser-level cache time (seconds, Expires header)")},
			{"server_uids", b(true, "Caching message UIDs when searching and sorting (threading)")},
			{"system_data", b(true)},
		}},
		{"imap", []kdef{
			{"use_force_selection", b(false)},
			{"use_expunge_all_on_delete", b(false)},
			{"message_list_fast_simple_search", b(true)},
			{"message_list_permanent_filter", s("")},
			{"message_all_headers", b(false)},
			{"show_login_alert", b(true)},
			{"fetch_new_messages", b(true)},
		}},
		{"labs", []kdef{
			{"allow_message_append", b(false, "Allow drag & drop .eml files from system into messages list")},
			{"smtp_show_server_errors", b(false)},
			{"mail_func_clear_headers", b(true, "PHP mail() remove To and Subject headers")},
			{"mail_func_additional_parameters", b(false, "PHP mail() set -f emailaddress")},
			{"folders_spec_limit", i(50)},
			{"curl_proxy", s("")},
			{"curl_proxy_auth", s("")},
			{"curl_verify_peer", b(true)},
			{"custom_login_link", s("")},
			{"custom_logout_link", s("")},
			{"use_local_proxy_for_external_images", b(true)},
			{"image_exif_auto_rotate", b(false)},
			{"cookie_default_path", s("")},
			{"cookie_default_secure", b(false)},
			{"replace_env_in_configuration", s("")},
			{"boundary_prefix", s("")},
			{"dev_email", s("")},
			{"dev_password", s("")},
		}},
		{"version", []kdef{
			{"current", s("")},
			{"saved", s("")},
		}},
	}
}

// NewEngine builds the engine for dataDir's application.ini and loads it.
func NewEngine(dataDir string) (*Engine, error) {
	e := &Engine{
		file:   filepath.Join(dataDir, "configs", "application.ini"),
		header: "; SnappyMail configuration file\n; Please don't add custom parameters here, those will be overwritten",
		keys:   make(map[string][]string),
		data:   make(map[string]map[string]*Param),
	}
	for _, sd := range defaultValues(dataDir) {
		e.sections = append(e.sections, sd.name)
		e.data[sd.name] = make(map[string]*Param)
		for _, kd := range sd.keys {
			p := &Param{Value: kd.p.value}
			if kd.p.hasD {
				meta := []any{kd.p.desc}
				if len(kd.p.opts) > 0 {
					meta = append(meta, kd.p.opts)
				}
				p.Meta = meta
			} else if len(kd.p.opts) > 0 {
				p.Meta = []any{nil, kd.p.opts}
			}
			e.data[sd.name][kd.name] = p
			e.keys[sd.name] = append(e.keys[sd.name], kd.name)
		}
	}
	if err := e.Load(); err != nil {
		return nil, err
	}
	return e, nil
}

// phpBool mirrors PHP (bool)$string cast for ini values (On/Off/1/0/yes/no).
func phpBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "off", "no", "false", "none":
		return false
	}
	return true
}

// Load reads application.ini over the defaults (PHP AbstractConfig::Load).
func (e *Engine) Load() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := os.Stat(e.file); err != nil {
		return nil // defaults stand (PHP would Save() here; we don't touch prod files on boot)
	}
	f, err := ini.LoadSources(ini.LoadOptions{SkipUnrecognizableLines: true}, e.file)
	if err != nil {
		return err
	}
	for _, sec := range f.Sections() {
		name := sec.Name()
		if name == "DEFAULT" {
			continue
		}
		if _, ok := e.data[name]; !ok {
			e.sections = append(e.sections, name)
			e.data[name] = make(map[string]*Param)
		}
		for _, k := range sec.Keys() {
			e.setLocked(name, k.Name(), k.String())
		}
	}
	// PHP Application::Load(): invalid time_zone falls back to UTC
	if tz, ok := e.getLocked("logs", "time_zone"); ok {
		if sv, _ := tz.(string); !isKnownTimezone(sv) {
			e.setLocked("logs", "time_zone", "UTC")
		}
	}
	return nil
}

func isKnownTimezone(z string) bool {
	i := sort.SearchStrings(Timezones, z)
	return i < len(Timezones) && Timezones[i] == z
}

func (e *Engine) setLocked(section, key, raw string) {
	p, ok := e.data[section][key]
	if !ok {
		// preserve unknown/custom keys as strings (PHP would drop them on save;
		// smgo keeps them so custom keys like change_password_command survive)
		p = &Param{Value: raw}
		e.data[section][key] = p
		e.keys[section] = append(e.keys[section], key)
		return
	}
	switch p.Value.(type) {
	case bool:
		p.Value = phpBool(raw)
	case int:
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err == nil {
			p.Value = n
		}
	case float64:
		fv, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err == nil {
			p.Value = fv
		}
	default:
		p.Value = raw
	}
}

// Set coerces to the default type like PHP Set().
func (e *Engine) Set(section, key string, value any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p, ok := e.data[section][key]
	if !ok {
		if section != "custom" {
			return
		}
		p = &Param{Value: fmt.Sprint(value)}
		e.data[section][key] = p
		e.keys[section] = append(e.keys[section], key)
		if !contains(e.sections, section) {
			e.sections = append(e.sections, section)
		}
		return
	}
	switch p.Value.(type) {
	case bool:
		p.Value = toBoolAny(value)
	case int:
		p.Value = toIntAny(value)
	case float64:
		p.Value = toFloatAny(value)
	default:
		p.Value = fmt.Sprint(value)
	}
}

func toBoolAny(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return phpBool(t)
	case float64:
		return t != 0
	case int:
		return t != 0
	}
	return false
}

func toIntAny(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	case bool:
		if t {
			return 1
		}
	}
	return 0
}

func toFloatAny(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case int:
		return float64(t)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(t), 64)
		return f
	}
	return 0
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func (e *Engine) getLocked(section, key string) (any, bool) {
	if p, ok := e.data[section][key]; ok {
		return p.Value, true
	}
	return nil, false
}

// Get returns the raw typed value.
func (e *Engine) Get(section, key string) any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	v, _ := e.getLocked(section, key)
	return v
}

// GetStr returns a string value (bools rendered as PHP "1"/"", others formatted).
func (e *Engine) GetStr(section, key, def string) string {
	v, ok := e.getLocked(section, key)
	if !ok {
		return def
	}
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	}
	return def
}

// GetBool returns a bool value.
func (e *Engine) GetBool(section, key string, def bool) bool {
	v, ok := e.getLocked(section, key)
	if !ok {
		return def
	}
	if bv, ok := v.(bool); ok {
		return bv
	}
	return toBoolAny(v)
}

// GetInt returns an int value.
func (e *Engine) GetInt(section, key string, def int) int {
	v, ok := e.getLocked(section, key)
	if !ok {
		return def
	}
	if iv, ok := v.(int); ok {
		return iv
	}
	return toIntAny(v)
}

// GetFloat returns a float value.
func (e *Engine) GetFloat(section, key string, def float64) float64 {
	v, ok := e.getLocked(section, key)
	if !ok {
		return def
	}
	if fv, ok := v.(float64); ok {
		return fv
	}
	return toFloatAny(v)
}

// SetStr sets a string-typed param (PHP Set() coerces by default type anyway).
func (e *Engine) SetStr(section, key, val string) { e.Set(section, key, val) }

// Save writes application.ini exactly like PHP AbstractConfig::Save().
func (e *Engine) Save() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	var b strings.Builder
	b.WriteString(e.header)
	b.WriteString("\n")
	for _, sec := range e.sections {
		keys := e.keys[sec]
		if len(keys) == 0 {
			continue
		}
		b.WriteString("\n[" + sec + "]\n")
		first := true
		for _, key := range keys {
			p := e.data[sec][key]
			if len(p.Meta) > 0 {
				if desc, ok := p.Meta[0].(string); ok && desc != "" {
					if !first {
						b.WriteString("\n")
					}
					for _, line := range strings.Split(strings.ReplaceAll(desc, "\r", ""), "\n") {
						b.WriteString("; " + line + "\n")
					}
				}
			}
			first = false
			b.WriteString(key + " = " + iniValue(p.Value) + "\n")
		}
	}
	tmp := e.file + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, e.file)
}

func iniValue(v any) string {
	switch t := v.(type) {
	case bool:
		if t {
			return "On"
		}
		return "Off"
	case int:
		return strconv.Itoa(t)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	default:
		s := fmt.Sprint(v)
		q := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
		return `"` + q + `"`
	}
}

// JSON returns the full config in PHP jsonSerialize shape:
// {section: {key: [value, desc?, options?]}}.
func (e *Engine) JSON() map[string]map[string][]any {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make(map[string]map[string][]any, len(e.sections))
	for _, sec := range e.sections {
		m := make(map[string][]any, len(e.keys[sec]))
		for _, key := range e.keys[sec] {
			m[key] = e.data[sec][key].json()
		}
		out[sec] = m
	}
	return out
}

// SectionMap renders one section as map[string]string; bools become
// PHP-legacy "On"/"Off" strings.
func (e *Engine) SectionMap(section string) map[string]string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	m := make(map[string]string)
	for _, key := range e.keys[section] {
		switch t := e.data[section][key].Value.(type) {
		case bool:
			if t {
				m[key] = "On"
			} else {
				m[key] = "Off"
			}
		case int:
			m[key] = strconv.Itoa(t)
		case float64:
			m[key] = strconv.FormatFloat(t, 'g', -1, 64)
		default:
			m[key] = fmt.Sprint(t)
		}
	}
	return m
}

// SetVersion stamps version/current + version/saved like PHP Save().
func (e *Engine) SetVersion(current, saved string) {
	e.Set("version", "current", current)
	e.Set("version", "saved", saved)
}
