package assets

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/ini.v1"
)

// PluginAsset describes the FRONTEND part of a PHP plugin whose backend smgo
// implements natively (PHP code is never executed). change-password today:
// its JS registers a user-settings pane; templates/langs/config come from the
// plugin directory in _data_.
type PluginAsset struct {
	Name          string
	JSFiles       []string          // absolute paths, concatenated into ?/Plugins
	TemplateFiles []string          // absolute .html paths
	LangFiles     map[string]string // lang code -> absolute .ini path
	Config        map[string]any    // AllowedInJs properties (appdata Plugins[name])
}

// LoadKnownPlugins scans the data dir for supported plugin frontends.
// A plugin is served only when its id appears in enabledList
// (config plugins/enabled_list, PHP Repository::enablePackage parity).
func LoadKnownPlugins(dataDir string, enabledList []string) []*PluginAsset {
	enabled := func(id string) bool {
		for _, x := range enabledList {
			if strings.EqualFold(strings.TrimSpace(x), id) {
				return true
			}
		}
		return false
	}
	var res []*PluginAsset

	base := filepath.Join(dataDir, "plugins", "change-password")
	if enabled("change-password") {
	if st, err := os.Stat(base); err == nil && st.IsDir() {
		p := &PluginAsset{Name: "change-password", LangFiles: map[string]string{}}
		if js := filepath.Join(base, "js", "ChangePasswordUserSettings.js"); fileExists(js) {
			p.JSFiles = append(p.JSFiles, js)
		}
		if tpl := filepath.Join(base, "templates", "SettingsChangePassword.html"); fileExists(tpl) {
			p.TemplateFiles = append(p.TemplateFiles, tpl)
		}
		if entries, err := os.ReadDir(filepath.Join(base, "langs")); err == nil {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".ini") {
					p.LangFiles[strings.TrimSuffix(e.Name(), ".ini")] =
						filepath.Join(base, "langs", e.Name())
				}
			}
		}
		// defaults from plugin configMapping, overridden by configs/plugin-change-password.json
		p.Config = map[string]any{"pass_min_length": 10, "pass_min_strength": 70}
		if b, err := os.ReadFile(filepath.Join(dataDir, "configs", "plugin-change-password.json")); err == nil {
			var raw struct {
				Plugin struct {
					PassMinLength   *int `json:"pass_min_length"`
					PassMinStrength *int `json:"pass_min_strength"`
				} `json:"plugin"`
			}
			if json.Unmarshal(b, &raw) == nil {
				if raw.Plugin.PassMinLength != nil {
					p.Config["pass_min_length"] = *raw.Plugin.PassMinLength
				}
				if raw.Plugin.PassMinStrength != nil {
					p.Config["pass_min_strength"] = *raw.Plugin.PassMinStrength
				}
			}
		}
		if len(p.JSFiles) > 0 {
			res = append(res, p)
		}
	}
	}

	return res
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// ReloadPlugins rescans the native plugin frontends (after admin config edits).
func (a *Assets) ReloadPlugins(dataDir string, enabledList []string) {
	a.Plugins = LoadKnownPlugins(dataDir, enabledList)
}

// PluginsAppData renders appdata["Plugins"] (PHP Manager::InitAppData).
func (a *Assets) PluginsAppData() map[string]any {
	res := map[string]any{}
	for _, p := range a.Plugins {
		res[p.Name] = p.Config
	}
	return res
}

// HavePluginsJS mirrors Manager::HaveJs.
func (a *Assets) HavePluginsJS() bool {
	for _, p := range a.Plugins {
		if len(p.JSFiles) > 0 {
			return true
		}
	}
	return false
}

// CompilePluginsJS mirrors Manager::CompileJs.
func (a *Assets) CompilePluginsJS() string {
	var parts []string
	for _, p := range a.Plugins {
		for _, f := range p.JSFiles {
			if b, err := os.ReadFile(f); err == nil {
				parts = append(parts, string(b))
			}
		}
	}
	return strings.Join(parts, "\n")
}

// CompilePluginsTemplates mirrors Manager::CompileTemplate + compileTemplates:
// template id = basename without .html.
func (a *Assets) CompilePluginsTemplates() string {
	var sb strings.Builder
	for _, p := range a.Plugins {
		for _, f := range p.TemplateFiles {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			name := strings.TrimSuffix(filepath.Base(f), ".html")
			body := reScriptTag.ReplaceAllString(string(b), "<$1x-script")
			sb.WriteString(`<template id="`)
			sb.WriteString(name)
			sb.WriteString(`">`)
			sb.WriteString(body)
			sb.WriteString("</template>")
		}
	}
	return sb.String()
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// PluginsLangs merges plugin localization for the language (fallback en),
// returning nested section maps to deepMerge into the i18n payload.
func (a *Assets) PluginsLangs(lang string) map[string]any {
	out := map[string]any{}
	for _, p := range a.Plugins {
		file, ok := p.LangFiles[lang]
		if !ok {
			file, ok = p.LangFiles[lang[:min(len(lang), 2)]]
		}
		if !ok {
			file, ok = p.LangFiles["en"]
		}
		if !ok {
			continue
		}
		f, err := ini.LoadSources(ini.LoadOptions{}, file)
		if err != nil {
			continue
		}
		for _, sec := range f.Sections() {
			if sec.Name() == ini.DefaultSection {
				continue
			}
			m, _ := out[sec.Name()].(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			for _, k := range sec.Keys() {
				m[k.Name()] = k.Value()
			}
			out[sec.Name()] = m
		}
	}
	return out
}

// PluginsHash is a stable cache token over plugin assets.
func (a *Assets) PluginsHash() string {
	var sb strings.Builder
	for _, p := range a.Plugins {
		sb.WriteString(p.Name)
		for _, f := range append(append([]string{}, p.JSFiles...), p.TemplateFiles...) {
			if st, err := os.Stat(f); err == nil {
				sb.WriteString(f)
				sb.WriteString(st.ModTime().String())
			}
		}
	}
	return md5hex(sb.String())
}
