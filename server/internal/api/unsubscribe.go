package api

// RFC 8058 one-click unsubscribe (upstream 3.3.1 DoMessageUnsubscribe).
// The List-Unsubscribe headers are re-read from the mailbox, never taken
// from the request. The POST target is validated by allowedProxyURL and
// proxyDial (SSRF: private/link-local IPs and DNS-rebinding are blocked).

import (
	"bufio"
	"bytes"
	"net/http"
	"net/textproto"
	"regexp"
	"strings"
	"time"
)

var (
	reOneClick   = regexp.MustCompile(`(?i)List-Unsubscribe\s*=\s*One-Click`)
	reUnsubURL   = regexp.MustCompile(`(?i)<\s*(https:[^\s>]+)\s*>`)
	reUnsubMailto = regexp.MustCompile(`(?i)<\s*mailto:[^>]+\s*>`)
)

func (s *Server) DoMessageUnsubscribe(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	uid := uint32(c.paramInt("uid", 0))
	if folder == "" || uid == 0 {
		return false, nil
	}

	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, &APIError{NotifMailServerError, err.Error()}
	}
	defer cl.Close()

	buf, err := cl.FetchRaw(folder, uid)
	if err != nil {
		return nil, &APIError{NotifCantGetMessage, err.Error()}
	}
	var raw []byte
	for _, bs := range buf.BodySection {
		raw = bs.Bytes
		break
	}
	if raw == nil {
		return false, nil
	}
	mh, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw))).ReadMIMEHeader()
	if err != nil {
		return false, nil
	}

	if !reOneClick.MatchString(mh.Get("List-Unsubscribe-Post")) {
		return false, nil
	}
	// mailto-only unsubscribe cannot be done one-click from the server
	u := reUnsubURL.FindStringSubmatch(mh.Get("List-Unsubscribe"))
	if u == nil || reUnsubMailto.MatchString(mh.Get("List-Unsubscribe")) && !reUnsubURL.MatchString(mh.Get("List-Unsubscribe")) {
		return false, nil
	}
	target := strings.TrimSpace(u[1])
	if !allowedProxyURL(target) {
		return false, nil
	}

	client := &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext:         proxyDial,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader("List-Unsubscribe=One-Click"))
	if err != nil {
		return false, nil
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return false, nil
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300, nil
}
