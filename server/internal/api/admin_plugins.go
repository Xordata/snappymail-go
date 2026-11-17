package api

// Admin plugin/package actions. PHP plugin code is never executed (smgo
// design); the registry exposes installed plugin metadata parsed from
// index.php constants and serves the config form for natively-implemented
// plugins (change-password).

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	propSTRING      = 0
	propINT         = 1
	propSTRING_TEXT = 2
	propPASSWORD    = 3
	propSELECTION   = 4
	propBOOL        = 5
	propGROUP       = 7
)

type pluginInfo struct {
	ID          string
	Name        string
	Version     string
	Release     string
	Description string
	Category    string
}

var (
	rePluginConst = regexp.MustCompile(`(?ms)const\s+(.*?);`)
	reConstPair   = regexp.MustCompile(`([A-Z_]+)\s*=\s*'([^']*)'`)
)

// scanPlugins reads plugin metadata from _data_/plugins/*/index.php
// (handles grouped `const A = 'x', B = 'y';` blocks).
func (s *Server) scanPlugins() []pluginInfo {
	base := filepath.Join(s.Cfg.DataDir, "plugins")
	entries, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var res []pluginInfo
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		idx := filepath.Join(base, e.Name(), "index.php")
		b, err := os.ReadFile(idx)
		if err != nil {
			continue
		}
		info := pluginInfo{ID: e.Name()}
		text := string(b)
		var pairs [][2]string
		for _, block := range rePluginConst.FindAllStringSubmatch(text, -1) {
			for _, m := range reConstPair.FindAllStringSubmatch(block[1], -1) {
				pairs = append(pairs, [2]string{m[1], m[2]})
			}
		}
		for _, m := range pairs {
			switch m[0] {
			case "NAME":
				info.Name = m[1]
			case "VERSION":
				info.Version = m[1]
			case "RELEASE":
				info.Release = m[1]
			case "DESCRIPTION":
				info.Description = m[1]
			case "CATEGORY":
				info.Category = m[1]
			}
		}
		if info.Name == "" {
			info.Name = e.Name()
		}
		res = append(res, info)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].ID < res[j].ID })
	return res
}

// pluginEnabledList returns config plugins/enabled_list entries.
func (s *Server) pluginEnabledList() []string {
	l := strings.ToLower(s.Cfg.Eng.GetStr("plugins", "enabled_list", ""))
	if strings.TrimSpace(l) == "" {
		return nil
	}
	var res []string
	for _, x := range strings.Split(l, ",") {
		if x = strings.TrimSpace(x); x != "" {
			res = append(res, x)
		}
	}
	return res
}

func (s *Server) setPluginEnabled(id string, enable bool) bool {
	list := s.pluginEnabledList()
	out := make([]string, 0, len(list)+1)
	for _, x := range list {
		if x != strings.ToLower(id) {
			out = append(out, x)
		}
	}
	if enable {
		out = append(out, strings.ToLower(id))
	}
	s.Cfg.Eng.Set("plugins", "enabled_list", strings.Join(out, ","))
	if s.saveConfig() != nil {
		return false
	}
	s.Assets.ReloadPlugins(s.Cfg.DataDir, out)
	return true
}

func (s *Server) readPluginConfig(id string) map[string]any {
	b, err := os.ReadFile(filepath.Join(s.Cfg.DataDir, "configs", "plugin-"+id+".json"))
	if err != nil {
		return map[string]any{}
	}
	var raw struct {
		Plugin map[string]any `json:"plugin"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return map[string]any{}
	}
	return raw.Plugin
}

func prop(name string, typ int, label, desc string, def any, value any) map[string]any {
	options := []any{}
	if sl, ok := def.([]any); ok {
		options = sl
		def = ""
	}
	return map[string]any{
		"@Object":   "Object/PluginProperty",
		"value":     value,
		"placeholder": "",
		"name":      name,
		"type":      typ,
		"label":     label,
		"default":   def,
		"options":   options,
		"desc":      desc,
	}
}

// changePasswordProperties ports ChangePasswordPlugin::configMapping()
// (core props + driver groups: pdo, ldap, poppassd).
func changePasswordProperties(cfg map[string]any) []any {
	get := func(key string, def any) any {
		if v, ok := cfg[key]; ok {
			return v
		}
		return def
	}
	res := []any{
		prop("pass_min_length", propINT, "Password minimum length", "Minimum length of the password", 10, get("pass_min_length", 10)),
		prop("pass_min_strength", propINT, "Password minimum strength", "Minimum strength of the password in %", 70, get("pass_min_strength", 70)),
		prop("check_hibp", propBOOL, "Check Have I Been Pwned", "Check if new passphrase is in a data breach", false, get("check_hibp", false)),
	}
	group := func(name string, props ...any) map[string]any {
		return map[string]any{
			"@Object": "Object/PluginProperty",
			"type":    propGROUP,
			"label":   name,
			"config":  props,
		}
	}
	res = append(res, group("pdo",
		prop("driver_pdo_enabled", propBOOL, "Enable PDO", "Change password in an SQL database", false, get("driver_pdo_enabled", false)),
		prop("driver_pdo_allowed_emails", propSTRING_TEXT, "Allowed emails", "Allowed emails, space as delimiter, wildcard supported. Example: user1@example.net user2@example1.net *@example2.net", "*", get("driver_pdo_allowed_emails", "*")),
		prop("pdo_dsn", propSTRING, "DSN", "", "mysql:host=localhost;dbname=snappymail;charset=utf8", get("pdo_dsn", "")),
		prop("pdo_user", propSTRING, "User", "", "", get("pdo_user", "")),
		prop("pdo_password", propPASSWORD, "Password", "", "", appDummy),
		prop("pdo_sql", propSTRING_TEXT, "Statement", "SQL statement (allowed wildcards :email, :oldpass, :newpass, :domain, :username, :login_name).", "UPDATE table SET password = *** WHERE (domain = :domain AND username = :username) OR loginname = :login_name", get("pdo_sql", "")),
		prop("pdo_encrypt", propSELECTION, "Encryption", "In what way do you want the passwords to be encrypted?", []any{"none", "bcrypt", "Argon2i", "Argon2id", "SHA256-CRYPT", "SHA512-CRYPT"}, get("pdo_encrypt", "")),
		prop("pdo_encryptprefix", propSTRING, "Encrypt prefix", "Optional encrypted password prefix, like {ARGON2I} or {BLF-CRYPT} or {SHA512-CRYPT}", "", get("pdo_encryptprefix", "")),
		prop("pdo_mysql_ssl", propBOOL, "MySQL SSL connection", "", false, get("pdo_mysql_ssl", false)),
		prop("pdo_mysql_ssl_verify", propBOOL, "MySQL SSL verify server cert", "Verify that certificate's Common Name of SAN matches the database server's hostname.", false, get("pdo_mysql_ssl_verify", false)),
		prop("pdo_mysql_ssl_ca", propSTRING, "MySQL SSL CA certificate file", "Path to a file containing the CA certificate used to sign the server certificate, or a CA bundle. Required for SSL/TLS connections to work.", "/etc/pki/tls/certs/ca-bundle.crt", get("pdo_mysql_ssl_ca", "")),
	))
	res = append(res, group("ldap",
		prop("driver_ldap_enabled", propBOOL, "Enable LDAP", "Change password in LDAP directory", false, get("driver_ldap_enabled", false)),
		prop("driver_ldap_allowed_emails", propSTRING_TEXT, "Allowed emails", "Allowed emails, space as delimiter, wildcard supported. Example: user1@example.net user2@example1.net *@example2.net", "*", get("driver_ldap_allowed_emails", "*")),
		prop("ldap_uri", propSTRING, "LDAP URI", "LDAP server URI(s), space separated", "ldap://localhost:389", get("ldap_uri", "")),
		prop("ldap_use_start_tls", propBOOL, "Use StartTLS", "", true, get("ldap_use_start_tls", true)),
		prop("ldap_user_dn_format", propSTRING, "User DN format", "LDAP user dn format. Supported tokens: {email}, {email:user}, {email:domain}, {login}, {domain}, {domain:dc}, {imap:login}, {imap:host}, {imap:port}, {gecos}", "uid={imap:login},ou=Users,{domain:dc}", get("ldap_user_dn_format", "")),
		prop("ldap_password_field", propSTRING, "Password field", "", "userPassword", get("ldap_password_field", "")),
		prop("ldap_password_enc_type", propSELECTION, "Encryption type", "In what way do you want the passwords to be encrypted?", []any{"SHA", "SSHA", "MD5", "Crypt", "Clear"}, get("ldap_password_enc_type", "")),
	))
	res = append(res, group("poppassd",
		prop("driver_poppassd_enabled", propBOOL, "Enable POPPASSD", "Change password via poppassd daemon", false, get("driver_poppassd_enabled", false)),
		prop("driver_poppassd_allowed_emails", propSTRING_TEXT, "Allowed emails", "Allowed emails, space as delimiter, wildcard supported. Example: user1@domain1.net user2@domain1.net *@domain2.net", "*", get("driver_poppassd_allowed_emails", "*")),
		prop("poppassd_host", propSTRING, "POPPASSD Host", "", "127.0.0.1", get("poppassd_host", "")),
		prop("poppassd_port", propINT, "POPPASSD Port", "", 106, get("poppassd_port", 106)),
	))
	return res
}

func (s *Server) registerAdminPluginActions() {
	s.Register("AdminPackagesList", s.DoAdminPackagesList)
	s.Register("AdminPackageInstall", s.DoAdminPackageInstall)
	s.Register("AdminPackageDelete", s.DoAdminPackageDelete)
	s.Register("AdminPluginLoad", s.DoAdminPluginLoad)
	s.Register("AdminPluginDisable", s.DoAdminPluginDisable)
	s.Register("AdminPluginSettingsUpdate", s.DoAdminPluginSettingsUpdate)
}

func (s *Server) DoAdminPackagesList(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	enabled := s.pluginEnabledList()
	list := []any{}
	for _, p := range s.scanPlugins() {
		en := false
		for _, e := range enabled {
			if e == strings.ToLower(p.ID) {
				en = true
			}
		}
		list = append(list, map[string]any{
			"type":         "plugin",
			"id":           p.ID,
			"name":         p.Name,
			"installed":    p.Version,
			"enabled":      en,
			"version":      "",
			"file":         "",
			"release":      p.Release,
			"desc":         p.Description,
			"canBeDeleted": true,
			"canBeUpdated": false,
		})
	}
	return map[string]any{"Real": false, "List": list, "Error": ""}, nil
}

func (s *Server) DoAdminPackageInstall(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	// PHP plugin packages cannot run inside the Go port.
	return false, nil
}

func (s *Server) DoAdminPackageDelete(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	id := c.paramStr("id")
	if id == "" || strings.ContainsAny(id, `/\`) {
		return false, nil
	}
	s.setPluginEnabled(id, false)
	dir := filepath.Join(s.Cfg.DataDir, "plugins", id)
	if err := os.RemoveAll(dir); err != nil {
		return false, nil
	}
	return true, nil
}

func (s *Server) DoAdminPluginLoad(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	id := c.paramStr("id")
	if id == "" {
		return false, nil
	}
	var found *pluginInfo
	plugins := s.scanPlugins()
	for i := range plugins {
		if plugins[i].ID == id {
			found = &plugins[i]
		}
	}
	if found == nil {
		return false, nil
	}
	cfg := s.readPluginConfig(id)
	config := []any{}
	switch id {
	case "change-password":
		config = changePasswordProperties(cfg)
	}
	return map[string]any{
		"@Object": "Object/Plugin",
		"id":      id,
		"name":    found.Name,
		"readme":  found.Description,
		"config":  config,
		"author":  "",
		"url":     "",
		"version": found.Version,
		"released": found.Release,
	}, nil
}

// pluginSupported mirrors ChangePasswordPlugin::Supported(): at least one
// driver enabled (or the smgo native change_password_command configured).
func (s *Server) pluginSupported(id string, cfg map[string]any) string {
	if id != "change-password" {
		return ""
	}
	for _, d := range []string{"driver_pdo_enabled", "driver_ldap_enabled", "driver_poppassd_enabled"} {
		if v, ok := cfg[d].(bool); ok && v {
			return ""
		}
	}
	if s.Cfg.ChangePasswordCommand != "" {
		return ""
	}
	return "There are no change-password drivers enabled"
}

func (s *Server) DoAdminPluginDisable(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	id := c.paramStr("id")
	if id == "" {
		return false, nil
	}
	disable := true
	if v, ok := c.P["disabled"]; ok {
		disable = paramBool(map[string]any{"v": v}, "v")
	}
	if !disable {
		plugins := s.scanPlugins()
		found := false
		for _, p := range plugins {
			if p.ID == id {
				found = true
			}
		}
		if !found {
			return nil, &APIError{notifInvalidPlugin, "Invalid plugin package"}
		}
		if msg := s.pluginSupported(id, s.readPluginConfig(id)); msg != "" {
			return nil, &APIError{notifUnsupportedPkg, msg}
		}
	}
	if !s.setPluginEnabled(id, !disable) {
		return false, nil
	}
	return true, nil
}

func (s *Server) DoAdminPluginSettingsUpdate(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	id := c.paramStr("id")
	if id == "" {
		return nil, &APIError{notifCantPluginConfig, "Can't save plugin settings"}
	}
	settings, _ := c.P["settings"].(map[string]any)
	merged := s.readPluginConfig(id)
	for k, v := range settings {
		if sv, ok := v.(string); ok && sv == appDummy {
			continue // unchanged password
		}
		merged[k] = v
	}
	b, err := json.MarshalIndent(map[string]any{"plugin": merged}, "", "    ")
	if err != nil {
		return nil, &APIError{notifCantPluginConfig, "Can't save plugin settings"}
	}
	path := filepath.Join(s.Cfg.DataDir, "configs", "plugin-"+id+".json")
	if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
		return nil, &APIError{notifCantPluginConfig, "Can't save plugin settings"}
	}
	s.Assets.ReloadPlugins(s.Cfg.DataDir, s.pluginEnabledList())
	return true, nil
}
