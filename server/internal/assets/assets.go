// Package assets serves the original SnappyMail release tree:
// Index.html template, boot files, themes, localization, KO templates.
package assets

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Assets is rooted at the release directory (contains snappymail/v/<ver>/).
type Assets struct {
	Root       string // e.g. U:\AISess\snappymail
	VersionDir string // e.g. U:\AISess\snappymail\snappymail\v\3.3.1
	Version    string // 3.3.1
	WebPath    string // "/"
	SRI        map[string]string
	Plugins    []*PluginAsset // natively-supported plugin frontends
}

func New(root string) (*Assets, error) {
	a := &Assets{Root: root, WebPath: "/"}
	vroot := filepath.Join(root, "snappymail", "v")
	entries, err := os.ReadDir(vroot)
	if err != nil {
		return nil, fmt.Errorf("release root %s: %w", vroot, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("no version dir under %s", vroot)
	}
	// pick the HIGHEST version dir (3.3.1 > 3.0.1); plain lexical sort of
	// dotted numeric components, PHP/Go upgrade path keeps old dirs around.
	best := entries[0].Name()
	vnum := func(s string) [4]int {
		var v [4]int
		var p int
		for i := 0; i < len(s) && p < 4; i++ {
			if s[i] >= '0' && s[i] <= '9' {
				v[p] = v[p]*10 + int(s[i]-'0')
			} else if s[i] == '.' {
				p++
			}
		}
		return v
	}
	for _, e := range entries[1:] {
		a, b := vnum(e.Name()), vnum(best)
		for i := range a {
			if a[i] != b[i] {
				if a[i] > b[i] {
					best = e.Name()
				}
				break
			}
		}
	}
	a.Version = best
	a.VersionDir = filepath.Join(vroot, a.Version)

	if b, err := os.ReadFile(a.VersionPath("static/sri.json")); err == nil {
		json.Unmarshal(b, &a.SRI)
	}
	return a, nil
}

// WebVersionPath is the URL prefix of the version dir under the given webPath
// (per-request, PHP Utils::WebPath parity; "" falls back to the default).
func (a *Assets) WebVersionPath(webPath string) string {
	if webPath == "" {
		webPath = a.WebPath
	}
	return webPath + "snappymail/v/" + a.Version + "/"
}

// WebStaticPath builds a static URL.
func (a *Assets) WebStaticPath(webPath, rel string) string {
	return a.WebVersionPath(webPath) + "static/" + rel
}

// VersionPath is a filesystem path inside the version dir.
func (a *Assets) VersionPath(rel string) string {
	return filepath.Join(a.VersionDir, filepath.FromSlash(rel))
}

// Read reads a file from the version dir.
func (a *Assets) Read(rel string) ([]byte, error) {
	return os.ReadFile(a.VersionPath(rel))
}

// ---- themes ----

// Themes lists available theme names.
func (a *Assets) Themes() []string {
	dir := a.VersionPath("themes")
	entries, _ := os.ReadDir(dir)
	var res []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), "styles.css")); err == nil {
				res = append(res, e.Name())
			}
		}
	}
	sort.Strings(res)
	return res
}

var reCSSSpace = regexp.MustCompile(`\s*([:;{},]+)\s*`)

// PHP compileCss: rewrite relative url() refs to theme base
// preg_replace('@(url\(["\']?)(\./)?([a-z]+[^:a-z])@', '$1{base}$3', ...)
var reCSSURL = regexp.MustCompile(`(url\(["']?)(\./)?([a-z]+[^:a-z])`)

// HasTheme reports whether a theme dir with styles.css exists.
func (a *Assets) HasTheme(name string) bool {
	if name == "" {
		return false
	}
	_, err := os.Stat(a.VersionPath("themes/" + name + "/styles.css"))
	return err == nil
}

// ThemeCSS returns minified theme css with url() refs rewritten.
func (a *Assets) ThemeCSS(webPath, name string) string {
	b, err := os.ReadFile(a.VersionPath("themes/" + name + "/styles.css"))
	if err != nil {
		return ""
	}
	base := a.WebVersionPath(webPath) + "themes/" + name + "/"
	css := strings.ReplaceAll(string(b), "@{base}", base)
	css = reCSSURL.ReplaceAllString(css, "${1}"+base+"${3}")
	return reCSSSpace.ReplaceAllString(css, "$1")
}

// ---- localization ----

// Languages lists language codes having user.json.
func (a *Assets) Languages(admin bool) []string {
	dir := a.VersionPath("app/localization")
	entries, _ := os.ReadDir(dir)
	var res []string
	fname := "user.json"
	if admin {
		fname = "admin.json"
	}
	for _, e := range entries {
		if e.IsDir() {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), fname)); err == nil {
				res = append(res, e.Name())
			}
		}
	}
	sort.Strings(res)
	return res
}

func readJSONMap(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// StaticI18N returns a label from {lang}/static.json (fallback en).
func (a *Assets) StaticI18N(lang, key string) string {
	for _, l := range []string{lang, "en"} {
		m := readJSONMap(a.VersionPath("app/localization/" + l + "/static.json"))
		if v, ok := m[key].(string); ok {
			return v
		}
	}
	return key
}

func deepMerge(base, over map[string]any) map[string]any {
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		if bm, ok := out[k].(map[string]any); ok {
			if vm, ok := v.(map[string]any); ok {
				out[k] = deepMerge(bm, vm)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func jsonEncode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// CompileLanguage builds the inline i18n JS exactly like PHP compileLanguage:
// document.documentElement.lang='xx'; rl.I18N={...}; rl.relativeTime={...};
func (a *Assets) CompileLanguage(lang string, admin bool) string {
	lang = strings.ReplaceAll(lang, "_", "-")
	langsFile := a.VersionPath("app/localization/langs.json")
	res := readJSONMap(langsFile)

	avail := a.Languages(admin)
	inAvail := func(k string) bool {
		for _, l := range avail {
			if l == k {
				return true
			}
		}
		return false
	}
	for _, key := range []string{"LANGS_NAMES", "LANGS_NAMES_EN"} {
		if m, ok := res[key].(map[string]any); ok {
			fm := make(map[string]any)
			for k, v := range m {
				if inAvail(k) {
					fm[k] = v
				}
			}
			res[key] = fm
		}
	}

	fname := "user.json"
	if admin {
		fname = "admin.json"
	}
	langData := readJSONMap(a.VersionPath("app/localization/" + lang + "/" + fname))
	res = deepMerge(res, langData)
	if len(a.Plugins) > 0 {
		res = deepMerge(res, a.PluginsLangs(lang))
	}

	// relativetimeformat with fallback lang -> xx -> en
	rtf := ""
	for _, l := range []string{lang, lang} {
		if len(l) > 2 {
			l = l[:2]
		}
		if b, err := os.ReadFile(a.VersionPath("app/localization/" + l + "/relativetimeformat.js")); err == nil {
			rtf = strings.TrimLeft(string(b), " \t")
			break
		}
		if len(lang) > 2 {
			break
		}
	}
	if rtf == "" {
		if b, err := os.ReadFile(a.VersionPath("app/localization/en/relativetimeformat.js")); err == nil {
			rtf = strings.TrimLeft(string(b), " \t")
		}
	}

	return fmt.Sprintf("document.documentElement.lang = '%s';\nrl.I18N=%s;\nrl.relativeTime = %s;",
		lang, jsonEncode(res), rtf)
}

// ---- KO templates ----

var reTemplateName = regexp.MustCompile(`[^a-zA-Z0-9]`)
var reScriptTag = regexp.MustCompile(`<(\/?)script`)
var reClearA = regexp.MustCompile(`[\r\n\t]+`)
var reClearB = regexp.MustCompile(`\s*/>`)
var reClearC = regexp.MustCompile(`(?i)\s*&nbsp;`)
var reClearD = regexp.MustCompile(`(?i)&nbsp;\s*`)
var reClearE = regexp.MustCompile(`>\s+<`)

// ClearHtmlOutput mimics RainLoop Utils::ClearHtmlOutput.
func ClearHtmlOutput(s string) string {
	s = strings.TrimSpace(s)
	s = reClearA.ReplaceAllString(s, " ")
	s = reClearD.ReplaceAllString(s, "\u00A0")
	s = reClearC.ReplaceAllString(s, "\u00A0")
	s = reClearB.ReplaceAllString(s, ">")
	s = reClearE.ReplaceAllString(s, "> <")
	return s
}

// CompileTemplates concatenates Views templates like ServiceActions::compileTemplates.
func (a *Assets) CompileTemplates(admin bool) string {
	dirs := []string{"Components", "User", "Common"}
	if admin {
		dirs[1] = "Admin"
	}
	var sb strings.Builder
	for _, dir := range dirs {
		suffix := ""
		if dir == "Components" {
			suffix = "Component"
		}
		full := a.VersionPath("app/templates/Views/" + dir)
		entries, err := os.ReadDir(full)
		if err != nil {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".html") {
				names = append(names, e.Name())
			}
		}
		sort.Strings(names)
		for _, n := range names {
			base := strings.TrimSuffix(n, ".html")
			tmplName := reTemplateName.ReplaceAllString(base+suffix, "")
			content, err := os.ReadFile(filepath.Join(full, n))
			if err != nil {
				continue
			}
			body := reScriptTag.ReplaceAllString(string(content), "<$1x-script")
			sb.WriteString(`<template id="`)
			sb.WriteString(tmplName)
			sb.WriteString(`">`)
			sb.WriteString(body)
			sb.WriteString("</template>")
		}
	}
	if !admin {
		sb.WriteString(a.CompilePluginsTemplates())
	}
	return strings.ReplaceAll(sb.String(), "&nbsp;", "\u00A0")
}
