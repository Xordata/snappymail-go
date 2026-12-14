package api

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ProxyExternal mirrors ServiceActions::ServiceProxyExternal: serve external
// message images through the server (labs use_local_proxy_for_external_images).
// SSRF guard = allowedProxyUri (GHSA-xpr6-5vj6-wq26): http(s) only, host must
// resolve to public unicast IPs only (no private/loopback/link-local/metadata).

func publicUnicastIP(ip net.IP) bool {
	// GHSA-c7cr-pr8h-mpp5 class hardening: unwrap the well-known NAT64 prefix
	// 64:ff9b::/96 (RFC 6052) so an internal IPv4 target cannot hide behind an
	// IPv6 address. Go's To4() already normalizes ::ffff:a.b.c.d and ::a.b.c.d
	// for the Is* checks below.
	if u := unwrapNAT64(ip); u != nil {
		ip = u
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() &&
		!ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified()
}

var nat64WellKnown *net.IPNet

func init() {
	_, nat64WellKnown, _ = net.ParseCIDR("64:ff9b::/96")
}

func unwrapNAT64(ip net.IP) net.IP {
	if len(ip) != 16 || !nat64WellKnown.Contains(ip) {
		return nil // plain v4 literal or outside the well-known prefix
	}
	return ip[12:16]
}

func publicIPs(host string) []net.IP {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}
	}
	ips, err := net.LookupIP(host)
	if err != nil {
		return nil
	}
	return ips
}

func allowedProxyURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	host := u.Hostname() // strips brackets/ port
	ips := publicIPs(host)
	if len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if !publicUnicastIP(ip) {
			return false
		}
	}
	return true
}

// proxyDial closes the DNS-rebinding TOCTOU: instead of checking one
// resolution and letting the transport dial another, it resolves once at
// connect time, validates every IP and dials a validated one. TLS SNI and
// certificate verification still use the original hostname (the transport
// wraps this connection with the URL's host as ServerName).
func proxyDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no addresses for %s", host)
	}
	for _, ipa := range ips {
		if !publicUnicastIP(ipa.IP) {
			return nil, fmt.Errorf("blocked address for %s", host)
		}
	}
	var d net.Dialer
	var lastErr error
	for _, ipa := range ips {
		c, err := d.DialContext(ctx, network, net.JoinHostPort(ipa.IP.String(), port))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func (s *Server) handleProxyExternal(w http.ResponseWriter, r *http.Request, segs []string) {
	notFound := func() { http.NotFound(w, r) }
	if len(segs) < 2 || segs[1] == "" {
		notFound()
		return
	}
	if s.Cfg.Labs["use_local_proxy_for_external_images"] != "On" {
		notFound()
		return
	}
	if s.AccountFromRequest(r) == nil { // PHP: getMainAccountFromToken()
		notFound()
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(segs[1])
	if err != nil {
		if raw, err = base64.URLEncoding.DecodeString(segs[1]); err != nil {
			notFound()
			return
		}
	}
	target := strings.TrimSpace(string(raw))
	if !allowedProxyURL(target) {
		notFound()
		return
	}
	w.Header().Set("X-Content-Location", target)

	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext:         proxyDial,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 2 || !allowedProxyURL(req.URL.String()) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		notFound()
		return
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; SnappyMail)")
	resp, err := client.Do(req)
	if err != nil {
		w.Header().Set("X-Content-Error", "fetch failed")
		notFound()
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		w.Header().Set("X-Content-Error", http.StatusText(resp.StatusCode))
		notFound()
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		notFound()
		return
	}
	// PHP: MimeType::fromStream (magic bytes) ?: response content-type header
	ct := http.DetectContentType(body)
	if !strings.HasPrefix(ct, "image/") {
		ct = resp.Header.Get("Content-Type")
		if i := strings.IndexByte(ct, ';'); i > 0 {
			ct = ct[:i]
		}
	}
	if !strings.HasPrefix(strings.ToLower(ct), "image/") {
		w.Header().Set("X-Content-Error", "not an image")
		notFound()
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public")
	w.Header().Set("Expires", time.Now().Add(30*24*time.Hour).UTC().Format(http.TimeFormat))
	w.Header().Set("X-Content-Redirect-Location", resp.Request.URL.String())
	w.Header().Set("Content-Length", itoa(len(body)))
	w.Write(body)
}
