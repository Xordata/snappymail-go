// Raw LSUB client: go-imap v2 (beta.9) has no LSUB command and maddy lacks
// LIST-EXTENDED (LIST SUBSCRIBED is rejected with BAD), so we speak minimal
// IMAP directly. PHP MailSo does the same via LSUB when LIST-EXTENDED is absent.
// Only implicit-TLS (port 993) connections are supported; STARTTLS callers get
// an error and fall back to PHP's "LSUB failed => assume subscribed" behavior.
package imapx

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"time"

	"smgo/internal/config"
)

// quoteIMAPString renders an IMAP quoted string.
// Callers must pre-validate with checkIMAPText: CR/LF/NUL cannot appear in a
// quoted string and would split the command line (cf. upstream GHSA-9cg5-w57w-g5f8).
func quoteIMAPString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// checkIMAPText rejects control characters that would break protocol framing
// (parity with upstream MailSo EscapeString throwing on CR/LF/NUL in 3.2.0).
func checkIMAPText(name, s string) error {
	if strings.ContainsAny(s, "\r\n\x00") {
		return fmt.Errorf("imapx: disallowed CR, LF or NUL in %s", name)
	}
	return nil
}

// readIMAPLine reads one CRLF-terminated line.
func readIMAPLine(br *bufio.Reader) (string, error) {
	line, err := br.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// parseLSUBName extracts the mailbox name from a "* LSUB (flags) "/" name" line.
func parseLSUBName(line string) (string, bool) {
	rest := strings.TrimSpace(line[len("* LSUB"):])
	// skip (flags)
	if strings.HasPrefix(rest, "(") {
		i := strings.Index(rest, ")")
		if i < 0 {
			return "", false
		}
		rest = strings.TrimSpace(rest[i+1:])
	}
	// skip delimiter token
	var delim string
	if strings.HasPrefix(rest, `"`) {
		d, n, ok := scanQuoted(rest)
		if !ok {
			return "", false
		}
		delim, rest = d, strings.TrimSpace(rest[n:])
	} else {
		f := strings.Fields(rest)
		if len(f) == 0 {
			return "", false
		}
		delim, rest = f[0], strings.TrimSpace(rest[len(f[0]):])
	}
	_ = delim
	// mailbox: quoted string, literal or atom
	if strings.HasPrefix(rest, "{") {
		var n int
		if _, err := fmt.Sscanf(rest, "{%d}", &n); err == nil {
			// literal follows the header line; caller already stripped CRLF,
			// maddy does not use literals for LSUB names — bail out.
			return "", false
		}
	}
	if strings.HasPrefix(rest, `"`) {
		name, _, ok := scanQuoted(rest)
		return name, ok
	}
	return rest, rest != ""
}

// scanQuoted reads a quoted string at the start of s, returns value and length consumed.
func scanQuoted(s string) (string, int, bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
			if i >= len(s) {
				return "", 0, false
			}
			b.WriteByte(s[i])
		case '"':
			return b.String(), i + 1, true
		default:
			b.WriteByte(s[i])
		}
	}
	return "", 0, false
}

// LSUBSubscribed opens a fresh IMAP session and returns the set of subscribed
// folder names.
func LSUBSubscribed(conn config.Conn, login, pass string, globalVerify bool) (map[string]bool, error) {
	if conn.Type != 1 {
		return nil, fmt.Errorf("lsub: only implicit TLS supported")
	}
	if err := checkIMAPText("login", login); err != nil {
		return nil, err
	}
	if err := checkIMAPText("password", pass); err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(conn.Host, fmt.Sprint(conn.Port))
	verify := globalVerify
	if conn.SSL.VerifyPeer != nil {
		verify = *conn.SSL.VerifyPeer
	}
	tlsCfg := &tls.Config{ServerName: conn.Host}
	if !verify {
		tlsCfg.InsecureSkipVerify = true
	}
	d := &net.Dialer{Timeout: 30 * time.Second}
	raw, err := tls.DialWithDialer(d, "tcp", addr, tlsCfg)
	if err != nil {
		return nil, fmt.Errorf("lsub dial %s: %w", addr, err)
	}
	defer raw.Close()
	_ = raw.SetDeadline(time.Now().Add(60 * time.Second))
	br := bufio.NewReader(raw)

	send := func(s string) error { _, e := raw.Write([]byte(s + "\r\n")); return e }

	// greeting
	if _, err := readIMAPLine(br); err != nil {
		return nil, err
	}
	// LOGIN
	if err := send("a1 LOGIN " + quoteIMAPString(login) + " " + quoteIMAPString(pass)); err != nil {
		return nil, err
	}
	for {
		line, err := readIMAPLine(br)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(line, "a1 ") {
			if !strings.HasPrefix(line, "a1 OK") {
				return nil, fmt.Errorf("lsub login: %s", line)
			}
			break
		}
	}
	// LSUB "" "*"
	if err := send(`a2 LSUB "" "*"`); err != nil {
		return nil, err
	}
	res := map[string]bool{}
	for {
		line, err := readIMAPLine(br)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(line, "a2 ") {
			if !strings.HasPrefix(line, "a2 OK") {
				return nil, fmt.Errorf("lsub: %s", line)
			}
			break
		}
		if strings.HasPrefix(line, "* LSUB ") {
			if name, ok := parseLSUBName(line); ok {
				res[name] = true
			}
		}
	}
	_ = send("a3 LOGOUT")
	return res, nil
}
