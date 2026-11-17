// CSP + Sec-Fetch parity with SnappyMail 3.0.1:
//   SnappyMail\HTTP\CSP (csp.php), Api::getCSP (Api.php), Service.php:115/235-259,
//   SnappyMail\HTTP\SecFetch (secfetch.php).
package api

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"smgo/internal/config"
)

// cspBuilder mirrors SnappyMail\HTTP\CSP directive handling.
type cspBuilder struct {
	order      []string
	directives map[string][]string
	report     bool
	reportOnly bool
}

func newCSP(cfg *config.Engine) *cspBuilder {
	b := &cspBuilder{directives: map[string][]string{}}
	add := func(d string, src ...string) {
		b.order = append(b.order, d)
		b.directives[d] = append([]string{}, src...)
	}
	// PHP defaults (csp.php), insertion order preserved
	add("base-uri", "'self'")
	add("default-src", "'self'", "data:")
	add("script-src", "'self'", "'unsafe-eval'")
	add("img-src", "'self'", "data:")
	add("media-src", "'self'", "data:")
	add("style-src", "'self'", "'unsafe-inline'")
	add("connect-src", "'self'", "data:", "keys.openpgp.org")

	// security/content_security_policy: "directive src...; directive src..."
	if extra := strings.TrimSpace(cfg.GetStr("security", "content_security_policy", "")); extra != "" {
		for _, part := range strings.Split(extra, ";") {
			fields := strings.Fields(part)
			if len(fields) == 0 {
				continue
			}
			d := fields[0]
			if _, ok := b.directives[d]; !ok {
				b.order = append(b.order, d)
				b.directives[d] = []string{}
			}
			b.directives[d] = append(b.directives[d], fields[1:]...)
		}
	}
	b.report = cfg.GetBool("security", "csp_report", false)
	// PHP quirk: debug.enable turns CSP into report-only mode
	b.reportOnly = cfg.GetBool("debug", "enable", false)
	return b
}

func (b *cspBuilder) add(directive, source string) {
	if _, ok := b.directives[directive]; !ok {
		b.order = append(b.order, directive)
		b.directives[directive] = []string{}
	}
	b.directives[directive] = append(b.directives[directive], source)
}

// getCSP parity (Api::getCSP): favicon host, external-image proxy rules, script nonce.
func (s *Server) getCSP(nonce string) *cspBuilder {
	cfg := s.Cfg.Eng
	b := newCSP(cfg)
	if fav := cfg.GetStr("webmail", "favicon_url", ""); fav != "" {
		if host := urlHost(fav); host != "" {
			b.add("img-src", host)
		}
	}
	if !cfg.GetBool("labs", "use_local_proxy_for_external_images", false) {
		b.add("img-src", "https:")
		b.add("img-src", "http:")
	}
	if nonce != "" {
		b.add("script-src", "'nonce-"+nonce+"'")
	}
	return b
}

// String renders the header value (PHP __toString: report-uri stripped, then re-added when reporting).
func (b *cspBuilder) String(webPath string) string {
	order := make([]string, 0, len(b.order))
	seen := map[string]bool{}
	for _, d := range b.order {
		if d != "report-uri" && !seen[d] {
			seen[d] = true
			order = append(order, d)
		}
	}
	if b.report || b.reportOnly {
		order = append(order, "report-to")
		b.directives["report-to"] = append(b.directives["report-to"], "csp-endpoint")
		order = append(order, "report-uri")
		b.directives["report-uri"] = []string{webPath + "?/CspReport"}
	}
	var parts []string
	for _, d := range order {
		srcs := b.directives[d]
		uniq := make([]string, 0, len(srcs))
		seenS := map[string]bool{}
		for _, s := range srcs {
			if !seenS[s] {
				seenS[s] = true
				uniq = append(uniq, s)
			}
		}
		parts = append(parts, d+" "+strings.Join(uniq, " "))
	}
	return strings.Join(parts, "; ")
}

// setHeaders applies CSP + X-Frame-Options (PHP CSP::setHeaders).
func (b *cspBuilder) setHeaders(w http.ResponseWriter, webPath string) {
	value := b.String(webPath)
	if b.report || b.reportOnly {
		w.Header().Set("Reporting-Endpoints", `csp-endpoint="`+webPath+"?/CspReport"+`"`)
	}
	if b.reportOnly {
		w.Header().Set("Content-Security-Policy-Report-Only", value)
	} else {
		w.Header().Set("Content-Security-Policy", value)
	}
	fa := b.directives["frame-ancestors"]
	if len(fa) == 0 || contains(fa, "none") {
		w.Header().Set("X-Frame-Options", "DENY")
	}
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// urlHost extracts the host from an absolute URL (PHP parse_url parity, minimal).
func urlHost(u string) string {
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
	} else {
		return ""
	}
	if j := strings.IndexAny(u, "/?#"); j >= 0 {
		u = u[:j]
	}
	if k := strings.LastIndex(u, "@"); k >= 0 {
		u = u[k+1:]
	}
	if c := strings.Index(u, ":"); c >= 0 {
		u = u[:c]
	}
	return u
}

// webPathFor derives the app base path from the request (PHP Utils::WebPath):
// "/mail/index.php" or "/mail/" -> "/mail/".
func webPathFor(r *http.Request) string {
	// nginx-mounted subpath: proxy_pass strips the prefix and sets
	// X-Forwarded-Prefix (e.g. "/mail") — that is the authoritative webPath.
	if p := strings.TrimSpace(r.Header.Get("X-Forwarded-Prefix")); p != "" && p != "/" {
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if !strings.HasSuffix(p, "/") {
			p += "/"
		}
		return p
	}
	p := r.URL.Path
	if !strings.HasSuffix(p, "/") {
		if i := strings.LastIndex(p, "/"); i >= 0 {
			p = p[:i+1]
		}
	}
	return p
}

// newNonce: PHP SnappyMail\UUID::generate() — v4 UUID for the index inline script.
func newNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ------------------------------------------------------------- Sec-Fetch guard

var secRulePart = regexp.MustCompile(`(dest|mode|site)=([^,]+)`)

// secFetchMatchAnyRule: SnappyMail\HTTP\SecFetch::matchAnyRule parity.
// Default rules "site=same-origin;site=none" plus security/secfetch_allow extras.
// No Sec-Fetch-Site header at all => allow (old clients).
func secFetchMatchAnyRule(r *http.Request, rules string) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "" {
		return true
	}
	dest := r.Header.Get("Sec-Fetch-Dest")
	mode := r.Header.Get("Sec-Fetch-Mode")
	all := "site=same-origin;site=none;" + rules
	for _, rule := range strings.Split(all, ";") {
		ms := secRulePart.FindAllStringSubmatch(rule, -1)
		if len(ms) == 0 {
			continue
		}
		data := map[string]string{"dest": "", "mode": "", "site": ""}
		for _, m := range ms {
			data[m[1]] = m[2]
		}
		// PHP: site() compares against header ?? 'none' (header is set here)
		if data["site"] != "" && data["site"] != site {
			continue
		}
		if data["dest"] != "" && dest != "" && data["dest"] != dest {
			continue
		}
		if data["mode"] != "" && mode != "" && data["mode"] != mode {
			continue
		}
		return true
	}
	return false
}

func secFetchUser(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-User") == "?1"
}

// denySecFetch renders the PHP 403 ErrorTemplates body in plain form.
func denySecFetch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, "Access Denied.\nDisallowed Sec-Fetch\nDest: %s\nMode: %s\nSite: %s\nUser: %s\n",
		r.Header.Get("Sec-Fetch-Dest"), r.Header.Get("Sec-Fetch-Mode"),
		r.Header.Get("Sec-Fetch-Site"), boolStr(secFetchUser(r)))
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
