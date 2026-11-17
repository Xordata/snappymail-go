package api

import (
	"regexp"
	"strings"
)

// authResult is one parsed Authentication-Results entry:
// [status, domain, full line] — same shape as PHP AuthStatuses() rows.
type authResult [3]string

var (
	reAuthStatus  = regexp.MustCompile(`(?i)(dkim|dmarc|spf)=([a-z0-9]+)`)
	reAuthDomain  = regexp.MustCompile(`(?i)(?:header\.(?:d|i|from)|smtp\.mailfrom)="?([^\s;"]+)`)
	reAuthIDVer   = regexp.MustCompile(`\s+\d+$`)
	reAuthWS      = regexp.MustCompile(`[\s]+`)
	reXdStatus    = regexp.MustCompile(`(?i)status\s*=\s*"([a-zA-Z0-9]+)"`)
	reXdSigner    = regexp.MustCompile(`(?i)signer\s*=\s*"([^";]+)"`)
)

// authservID extracts the authserv-id (first field before ';', comments and
// trailing version stripped) exactly like PHP HeaderCollection::AuthStatuses.
func authservID(v string) string {
	id := v
	if i := strings.Index(v, ";"); i >= 0 {
		id = v[:i]
	}
	// strip (comment) parts
	for {
		s := strings.IndexByte(id, '(')
		if s < 0 {
			break
		}
		e := strings.IndexByte(id[s:], ')')
		if e < 0 {
			break
		}
		id = id[:s] + " " + id[s+e+1:]
	}
	id = strings.TrimSpace(id)
	id = reAuthIDVer.ReplaceAllString(id, "")
	return strings.ToLower(strings.Trim(id, " \t\""))
}

// authStatuses ports MailSo\Mime\HeaderCollection::AuthStatuses (RFC 8601).
// arValues / xdkimValues are the raw multi-values of the respective headers.
// trustedIDs = config security/trusted_authserv_ids ("" → topmost authserv-id).
func authStatuses(arValues, xdkimValues []string, trustedIDs string) map[string][]authResult {
	res := map[string][]authResult{"dkim": {}, "dmarc": {}, "spf": {}}

	var trusted []string
	for _, t := range strings.FieldsFunc(strings.ToLower(strings.TrimSpace(trustedIDs)),
		func(r rune) bool { return r == ' ' || r == ',' || r == ';' || r == '\t' || r == '\n' }) {
		if t != "" {
			trusted = append(trusted, t)
		}
	}
	configured := len(trusted) > 0

	if len(arValues) > 0 {
		if len(trusted) == 0 {
			trusted = []string{authservID(arValues[0])}
		}
		var kept []string
		for _, v := range arValues {
			id := authservID(v)
			for _, t := range trusted {
				if t == id {
					kept = append(kept, v)
					break
				}
			}
		}
		if len(kept) > 0 {
			joined := strings.Join(kept, ";")
			joined = reAuthWS.ReplaceAllString(joined, " ")
			joined = strings.ReplaceAll(joined, "-bit key;", "-bit key,")
			for _, line := range strings.Split(joined, ";") {
				st := reAuthStatus.FindStringSubmatch(line)
				dm := reAuthDomain.FindStringSubmatch(line)
				if st != nil && dm != nil {
					typ := strings.ToLower(st[1])
					res[typ] = append(res[typ], authResult{strings.ToLower(st[2]), dm[1], strings.TrimSpace(line)})
				}
			}
		}
	}

	if len(res["dkim"]) == 0 && !configured {
		// X-DKIM-Authentication-Results: signer="hostinger.com" status="pass"
		// No authserv-id to tie it to: only the topmost header is read.
		for _, v := range xdkimValues {
			s := reAuthWS.ReplaceAllString(v, " ")
			st := reXdStatus.FindStringSubmatch(s)
			sg := reXdSigner.FindStringSubmatch(s)
			if st != nil && st[1] != "" && sg != nil && sg[1] != "" {
				res["dkim"] = append(res["dkim"], authResult{st[1], strings.TrimSpace(sg[1]), s})
			}
			break
		}
	}

	return res
}

// dkimStatusForFrom mirrors Message.php: an address gets the dkim status whose
// domain is contained in the address.
func dkimStatusForFrom(addr string, dkim []authResult) string {
	a := strings.ToLower(addr)
	status := "none"
	for _, d := range dkim {
		if strings.Contains(a, strings.ToLower(d[1])) {
			status = d[0]
		}
	}
	return status
}
