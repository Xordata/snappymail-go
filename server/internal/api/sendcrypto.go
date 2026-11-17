package api

// SendMessage crypto hooks — DoBuildMessage parity for the S/MIME and GnuPG
// sign/encrypt parameters (Actions/Messages.php lines ~1200-1400) plus the
// browser-side OpenPGP.js `signed`/`encrypted` payloads and `autocrypt`
// headers. The signed/encrypted content is the message ROOT PART MIME
// (everything after the header block), exactly like PHP's GetRootPart().

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"smgo/internal/gpgx"
	"smgo/internal/smimex"
)

// splitHeaderBody splits a serialized message into its header block
// (including the terminating blank line) and the MIME body.
func splitHeaderBody(msg []byte) ([]byte, []byte) {
	i := bytes.Index(msg, []byte("\r\n\r\n"))
	if i < 0 {
		return msg, nil
	}
	return msg[:i+4], msg[i+4:]
}

// splitRootCT pulls the Content-Type header (unfolding continuations) out of
// a header block; gomail writes the root part's Content-Type there.
func splitRootCT(hdr []byte) (rest []byte, ct string) {
	lines := strings.Split(string(hdr), "\r\n")
	var kept []string
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "	") {
			continue // continuation of the previous (dropped) line
		}
		if strings.HasPrefix(strings.ToLower(ln), "content-type:") {
			ct = strings.TrimSpace(ln[len("content-type:"):])
			// consume folded continuation lines
			for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "	")) {
				ct += " " + strings.TrimSpace(lines[i+1])
				i++
			}
			continue
		}
		kept = append(kept, ln)
	}
	return []byte(strings.Join(kept, "\r\n") + "\r\n\r\n"), ct
}

func newBoundary() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "----=_NextPart_smgo_" + hex.EncodeToString(b[:])
}

// base64Wrap re-wraps a single-line base64 string at 76 chars.
func base64Wrap(s string) string {
	var out strings.Builder
	for len(s) > 76 {
		out.WriteString(s[:76])
		out.WriteString("\r\n")
		s = s[76:]
	}
	out.WriteString(s)
	out.WriteString("\r\n")
	return out.String()
}

// wrapMultipart builds: CT header + blank + [--B content \r\n--B sighdr...\r\n--B--]
func wrapMultipart(contentType, content string, extraParts ...string) string {
	b := newBoundary()
	var sb strings.Builder
	sb.WriteString("Content-Type: " + contentType + `; boundary="` + b + `"` + "\r\n\r\n")
	sb.WriteString("--" + b + "\r\n")
	sb.WriteString(content)
	sb.WriteString("\r\n")
	for _, p := range extraParts {
		sb.WriteString("--" + b + "\r\n")
		sb.WriteString(p)
		sb.WriteString("\r\n")
	}
	sb.WriteString("--" + b + "--\r\n")
	return sb.String()
}

// mergePartIntoMessage moves the leading "Content-Type: ..." line of a
// replacement root part into the message header block (gomail-style: the
// root part's CT lives in the header block, body follows the blank line).
func mergePartIntoMessage(hdr []byte, part string) []byte {
	if !strings.HasPrefix(part, "Content-Type: ") {
		return append(append([]byte{}, hdr...), []byte(part)...)
	}
	i := strings.Index(part, "\r\n\r\n")
	if i < 0 {
		return append(append([]byte{}, hdr...), []byte(part)...)
	}
	ctLine := part[:i]
	rest := part[i+4:]
	h := hdr
	if bytes.HasSuffix(h, []byte("\r\n\r\n")) {
		h = h[:len(h)-2] // keep one CRLF, drop the blank line
	} else {
		h = append(append([]byte{}, h...), []byte("\r\n")...)
	}
	out := make([]byte, 0, len(h)+len(ctLine)+4+len(rest))
	out = append(out, h...)
	out = append(out, ctLine...)
	out = append(out, '\r', '\n', '\r', '\n')
	out = append(out, rest...)
	return out
}

// applyMessageCrypto signs/encrypts per the SendMessage params.
func (s *Server) applyMessageCrypto(c *Ctx, acc *Account, msg []byte) ([]byte, error) {
	_, hasEncCerts := c.P["encryptCertificates"]
	if c.paramStr("sign") != "S/MIME" && c.paramStr("signFingerprint") == "" &&
		c.paramStr("signCertificate") == "" && c.paramStr("encryptFingerprints") == "" && !hasEncCerts {
		return msg, nil
	}
	hdr, root := splitHeaderBody(msg)
	if root == nil {
		return msg, nil
	}
	// gomail writes the root part's Content-Type into the header block;
	// PHP signs/encrypts the root part WITH its MIME headers, so rebuild it.
	hdr, rootCT := splitRootCT(hdr)
	if rootCT != "" {
		rootCT = "Content-Type: " + rootCT
	}
	content := strings.TrimSuffix(rootCT+"\r\n\r\n"+string(root), "\r\n")

	sign := c.paramStr("sign")
	signFP := c.paramStr("signFingerprint")
	signPass := c.paramStr("signPassphrase")
	signCert := c.paramStr("signCertificate")
	signChain := c.paramStr("signCertificateChain")
	signKey := c.paramStr("signPrivateKey")
	var sm *smimex.SMime
	var g *gpgx.GPG

	if sign == "S/MIME" {
		// PHP: identity by identityID or From email with both cert+key set.
		idID := c.paramStr("identityID")
		fromEmail := ""
		if fl := parseAddrs(c.paramStr("from")); len(fl) > 0 {
			fromEmail = fl[0].Address
		}
		for _, id := range s.loadIdentitiesDir(acc.LocalDir) {
			if id.SmimeCertificate != "" && id.SmimeKey != "" &&
				(id.Id == idID || (fromEmail != "" && id.Email == fromEmail)) {
				signCert, signChain, signKey = id.SmimeCertificate, id.SmimeCertificateChain, id.SmimeKey
				break
			}
		}
	}

	if signFP != "" {
		g = s.gpgForMain(c)
		if g == nil {
			return nil, fmt.Errorf("GnuPG not available")
		}
		sig, err := g.SignDetached([]byte(content), signFP, signPass)
		if err != nil {
			return nil, fmt.Errorf("GnuPG sign() failed: %w", err)
		}
		if !strings.HasSuffix(sig, "\r\n") {
			sig += "\r\n"
		}
		content = wrapMultipart(
			`multipart/signed; micalg="pgp-sha256"; protocol="application/pgp-signature"`,
			content,
			"Content-Type: application/pgp-signature; name=\"signature.asc\"\r\n"+
				"Content-Transfer-Encoding: 7Bit\r\n\r\n"+sig)
	} else if signCert != "" && signKey != "" {
		var err error
		sm, err = s.smimeStore(c)
		if err != nil {
			return nil, err
		}
		sigB64, err := sm.Sign([]byte(content), signCert, signKey, signChain, signPass)
		if err != nil {
			return nil, err
		}
		content = wrapMultipart(
			`multipart/signed; micalg="sha-256"; protocol="application/pkcs7-signature"`,
			content,
			"Content-Type: application/pkcs7-signature; name=\"signature.p7s\"\r\n"+
				"Content-Transfer-Encoding: base64\r\n\r\n"+base64Wrap(sigB64))
	}

	// ---- encryption
	var fps []string
	if raw := c.paramStr("encryptFingerprints"); raw != "" {
		_ = json.Unmarshal([]byte(raw), &fps)
	}
	if len(fps) > 0 {
		if g == nil {
			g = s.gpgForMain(c)
		}
		if g == nil {
			return nil, fmt.Errorf("GnuPG not available")
		}
		armored, err := g.Encrypt([]byte(content), fps)
		if err != nil {
			return nil, fmt.Errorf("GnuPG encrypt() failed: %w", err)
		}
		if !strings.HasSuffix(armored, "\r\n") {
			armored += "\r\n"
		}
		content = wrapMultipart(`multipart/encrypted; protocol="application/pgp-encrypted"`,
			"Content-Type: application/pgp-encrypted\r\n"+
				"Content-Disposition: attachment\r\n"+
				"Content-Transfer-Encoding: 7Bit\r\n\r\nVersion: 1\r\n",
			"Content-Type: application/octet-stream\r\n"+
				"Content-Disposition: inline; filename=\"msg.asc\"\r\n"+
				"Content-Transfer-Encoding: 7Bit\r\n\r\n"+armored)
	} else if certs := stringSliceParam(c.P, "encryptCertificates"); len(certs) > 0 {
		if sm == nil {
			var err error
			sm, err = s.smimeStore(c)
			if err != nil {
				return nil, err
			}
		}
		// PHP: entries without a PEM marker are certificate ids resolved
		// against the store.
		resolved := make([]string, 0, len(certs))
		list, _ := sm.Certificates(false)
		for _, cert := range certs {
			if strings.Contains(cert, "-----BEGIN CERTIFICATE-----") {
				resolved = append(resolved, cert)
				continue
			}
			for _, cs := range list {
				if cs.ID == cert {
					if pemStr, err := sm.GetCertificate(cs.File); err == nil {
						cert = pemStr
					}
					break
				}
			}
			resolved = append(resolved, cert)
		}
		encB64, err := sm.Encrypt([]byte(content), resolved)
		if err != nil {
			return nil, err
		}
		content = "Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name=\"smime.p7m\"\r\n" +
			"Content-Transfer-Encoding: base64\r\n\r\n" + base64Wrap(encB64)
	}

	return mergePartIntoMessage(hdr, content), nil
}

// gpgForMain — GnuPG instance of the main account, nil when disabled/missing.
func (s *Server) gpgForMain(c *Ctx) *gpgx.GPG {
	main := s.pgpMain(c)
	if main == nil {
		return nil
	}
	g, err := s.gpgFor(main)
	if err != nil {
		return nil
	}
	return g
}

func stringSliceParam(p map[string]any, key string) []string {
	raw, ok := p[key].([]any)
	if !ok {
		return nil
	}
	var res []string
	for _, v := range raw {
		if s, ok := v.(string); ok && s != "" {
			res = append(res, s)
		}
	}
	return res
}

// clientCryptoRoot builds the root part for the browser OpenPGP.js payloads:
// `signed` (mailvelope: pre-serialized multipart/signed + boundary param)
// or `encrypted` (armored block → addPgpEncrypted wrapper). Returns "" when
// neither param is present. Result is the part Content-Type and body bytes
// (between/including boundary lines) for a single inline part.
func clientCryptoRoot(p *sendParams) (string, string) {
	if sSigned := p.Signed; sSigned != "" {
		aSigned := strings.SplitN(sSigned, "\r\n\r\n", 2)
		boundary := p.SignedBoundary
		body := ""
		if len(aSigned) == 2 {
			body = aSigned[1]
		}
		// PHP: part keeps the client multipart/signed CT with the client
		// boundary; body is the raw client content verbatim.
		return "multipart/signed; micalg=\"pgp-sha256\"; protocol=\"application/pgp-signature\"; boundary=\"" + boundary + "\"",
			body + "\r\n"
	}
	if sEnc := p.Encrypted; sEnc != "" {
		armored := reCRLF.ReplaceAllString(strings.TrimSpace(sEnc), "\r\n")
		b := newBoundary()
		body := "--" + b + "\r\n" +
			"Content-Type: application/pgp-encrypted\r\n" +
			"Content-Disposition: attachment\r\n" +
			"Content-Transfer-Encoding: 7Bit\r\n\r\nVersion: 1\r\n" +
			"--" + b + "\r\n" +
			"Content-Type: application/octet-stream\r\n" +
			"Content-Disposition: inline; filename=\"msg.asc\"\r\n" +
			"Content-Transfer-Encoding: 7Bit\r\n\r\n" + armored + "\r\n" +
			"--" + b + "--\r\n"
		return `multipart/encrypted; protocol="application/pgp-encrypted"; boundary="` + b + `"`, body
	}
	return "", ""
}
