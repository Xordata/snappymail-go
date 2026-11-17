package api

import (
	"bytes"
	"fmt"
	"io"
	mathrand "math/rand"
	"mime"
	netmail "net/mail"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"smgo/internal/smtpx"
)

// Misc user actions ported from RainLoop Actions/Messages.php + Folders.php:
// MessageSetKeyword, MessageSetSeenToAll, MessageUploadAttachments,
// FolderAppend, SendReadReceiptMessage.

// DoMessageSetKeyword — arbitrary keyword/label toggle (messageSetFlag wrapper).
func (s *Server) DoMessageSetKeyword(c *Ctx) (any, error) {
	kw := strings.TrimSpace(c.paramStr("keyword"))
	// MailSo MessageFlag::Keyword rejects these characters
	if kw == "" || strings.ContainsAny(kw, "\\{} %\"") {
		return nil, &APIError{NotifInvalidInput, "Invalid keyword"}
	}
	return s.flagAction(c, []string{kw})
}

// DoMessageSetSeenToAll — mark seen/unseen a UID list or the whole folder
// (threadUids empty => "1:*").
func (s *Server) DoMessageSetSeenToAll(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	seq := strings.TrimSpace(c.paramStr("threadUids"))
	if seq == "" {
		seq = "1:*"
	}
	add, del := []string{"\\Seen"}, []string(nil)
	if c.paramInt("setAction", 0) == 0 {
		add, del = nil, []string{"\\Seen"}
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if err := cl.StoreFlagsSeq(folder, seq, add, del); err != nil {
		return nil, &APIError{NotifMailServerError, err.Error()}
	}
	return true, nil
}

// DoMessageUploadAttachments — server-side copy of message attachments into
// the uploads dir so they can be re-attached when forwarding
// (Actions\Messages::DoMessageUploadAttachments).
func (s *Server) DoMessageUploadAttachments(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	raws, _ := c.P["attachments"].([]any)
	out := []any{}
	if len(raws) == 0 {
		return out, nil
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	upDir := s.uploadsDir(acc)
	for _, rkv := range raws {
		key, _ := rkv.(string)
		vals := decodeRawKey(key)
		if vals == nil {
			out = append(out, false)
			continue
		}
		folder, _ := vals["folder"].(string)
		uid := toUint32(vals["uid"])
		mimeIndex, _ := vals["mimeIndex"].(string)
		if folder == "" || uid == 0 {
			out = append(out, false)
			continue
		}
		tempBase := sha1Hex(key)
		// already uploaded? (PHP FileExists check)
		if existing, _ := filepath.Glob(filepath.Join(upDir, tempBase+".*")); len(existing) > 0 {
			name := filepath.Base(existing[0])
			mt := guessContentType(name, existing[0])
			out = append(out, map[string]any{"tempName": name, "mimeType": mt})
			continue
		}
		var data []byte
		var err error
		if mimeIndex == "" {
			// whole message (requestHash of a MessageModel)
			buf, ferr := cl.FetchRaw(folder, uid)
			if ferr == nil && len(buf.BodySection) > 0 {
				data = buf.BodySection[0].Bytes
			} else if ferr != nil {
				err = ferr
			}
		} else {
			data, err = cl.FetchPart(folder, uid, mimeIndex)
		}
		if err != nil || len(data) == 0 {
			out = append(out, false)
			continue
		}
		mt, _ := vals["mimeType"].(string)
		if mt == "" || mt == "application/octet-stream" {
			mt = http.DetectContentType(data)
		}
		ext := extForMime(mt)
		if err := os.MkdirAll(upDir, 0o700); err != nil {
			out = append(out, false)
			continue
		}
		if err := os.WriteFile(filepath.Join(upDir, tempBase+ext), data, 0o600); err != nil {
			out = append(out, false)
			continue
		}
		out = append(out, map[string]any{"tempName": tempBase + ext, "mimeType": mt})
	}
	return out, nil
}

func toUint32(v any) uint32 {
	switch t := v.(type) {
	case float64:
		if t > 0 {
			return uint32(t)
		}
	case string:
		if n, err := atoi(t); err == nil && n > 0 {
			return uint32(n)
		}
	}
	return 0
}

func extForMime(mt string) string {
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// guessContentType: file extension first, then content sniff.
func guessContentType(name, path string) string {
	if mt := mime.TypeByExtension(filepath.Ext(name)); mt != "" {
		return mt
	}
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		var buf [512]byte
		n, _ := f.Read(buf[:])
		return http.DetectContentType(buf[:n])
	}
	return "application/octet-stream"
}

// DoFolderAppend — append an uploaded rfc822 file to a folder
// (Actions\Folders::DoFolderAppend). Gated by labs/allow_message_append.
func (s *Server) DoFolderAppend(c *Ctx) (any, error) {
	if _, err := c.requireAccount(); err != nil {
		return nil, err
	}
	if s.Cfg.Labs["allow_message_append"] != "On" {
		return nil, &APIError{NotifUnknownError, "Permission denied"}
	}
	folder := c.paramStr("folder")
	if folder == "" {
		return nil, &APIError{NotifUnknownError, "No file"}
	}
	_, fh, err := c.R.FormFile("appendFile")
	if err != nil {
		return nil, &APIError{NotifUnknownError, "No file"}
	}
	f, err := fh.Open()
	if err != nil {
		return nil, &APIError{NotifUnknownError, "No file"}
	}
	defer f.Close()
	limit := int64(s.Cfg.AttachmentSizeLimitMB) * 1024 * 1024
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) == 0 || int64(len(data)) > limit {
		return nil, &APIError{NotifUnknownError, "Upload error"}
	}
	acc := c.Acc
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if _, err := cl.Append(folder, data, nil); err != nil {
		return nil, &APIError{NotifMailServerError, err.Error()}
	}
	return true, nil
}

// DoSendReadReceiptMessage — send the MDN reply and flag the source message
// with $mdnsent (Actions\Messages::DoSendReadReceiptMessage + buildReadReceiptMessage).
func (s *Server) DoSendReadReceiptMessage(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	readReceipt := strings.TrimSpace(c.paramStr("readReceipt"))
	subject := c.paramStr("subject")
	plain := c.paramStr("plain")
	if readReceipt == "" || subject == "" || plain == "" {
		return nil, &APIError{NotifUnknownError, "Unknown error"}
	}

	// GetIdentityByID($oAccount, '', true): primary identity, first, else account
	fromEmail, fromName := acc.Email, acc.Name
	for _, id := range s.loadIdentitiesDir(acc.LocalDir) {
		if id.Id == "" {
			if id.Email != "" {
				fromEmail = id.Email
			}
			if id.Name != "" {
				fromName = id.Name
			}
			break
		}
	}
	toAddrs := parseAddrs(readReceipt)
	if len(toAddrs) == 0 {
		return nil, &APIError{NotifInvalidRecipients, "Invalid recipients"}
	}

	domain := domainPart(fromEmail)
	if domain == "" {
		domain = "localhost"
	}
	msgID := fmt.Sprintf("<%d.%x@%s>", time.Now().UnixNano(), mathrand.Int63(), domain)

	body := strings.TrimSpace(plain)
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")

	var buf bytes.Buffer
	qpBody := qpEncode(body)
	fmt.Fprintf(&buf, "From: %s\r\n", (&netmail.Address{Address: fromEmail, Name: fromName}).String())
	fmt.Fprintf(&buf, "To: %s\r\n", toAddrs[0].Address)
	buf.WriteString("Subject: " + encodeSubject(subject) + "\r\n")
	buf.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	buf.WriteString("Message-ID: " + msgID + "\r\n")
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
	buf.WriteString("Content-Transfer-Encoding: quoted-printable\r\n")
	if s.Cfg.Eng.GetBool("security", "hide_x_mailer_header", true) {
		// PHP: DoesNotAddDefaultXMailer — no X-Mailer header at all
	} else {
		buf.WriteString("X-Mailer: SnappyMail WebMail\r\n")
	}
	buf.WriteString("\r\n")
	buf.WriteString(qpBody)

	dom := s.Domains.Resolve(acc.Email)
	if dom == nil {
		return nil, &APIError{NotifDomainNotAllowed, "Domain not allowed"}
	}
	smtpConn := s.smtpConn(dom)
	user := acc.SmtpLogin
	if user == "" {
		user = imapLoginName(acc.Email, smtpConn)
	}
	rcpts := []string{}
	for _, a := range toAddrs {
		rcpts = append(rcpts, a.Address)
	}
	if err := smtpx.Send(smtpConn, fromEmail, rcpts, buf.Bytes(), user, acc.Password, s.Cfg.VerifyCertificate); err != nil {
		return nil, &APIError{NotifCantSendMessage, err.Error()}
	}

	// flag the source message as answered (errors ignored, PHP parity)
	if folder := c.paramStr("messageFolder"); folder != "" {
		if uid := toUint32(c.P["messageUid"]); uid > 0 {
			if cl, _, err := s.dialAccount(acc); err == nil {
				_ = cl.StoreFlags(folder, []uint32{uid}, []string{"$mdnsent"}, nil)
				cl.Close()
			}
		}
	}
	return true, nil
}

// qpEncode quoted-printable-encodes UTF-8 text (soft line breaks at 76 chars),
// matching MailSo quoted-printable-encode stream filter closely enough.
func qpEncode(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	lineLen := 0
	writeOut := func(str string) {
		b.WriteString(str)
		lineLen += len(str)
	}
	flushLine := func() {
		if lineLen > 0 {
			b.WriteString("=\r\n") // soft break
			lineLen = 0
		}
	}
	for _, seg := range strings.Split(s, "\r\n") {
		if lineLen > 0 {
			b.WriteString("\r\n")
			lineLen = 0
		}
		words := []byte(seg)
		for i := 0; i < len(words); i++ {
			ch := words[i]
			var enc string
			if ch == '\t' || (ch >= 32 && ch <= 126 && ch != '=') {
				enc = string(ch)
			} else {
				enc = "=" + string([]byte{hexDigits[ch>>4], hexDigits[ch&0xf]})
			}
			if lineLen+len(enc) > 75 {
				flushLine()
			}
			writeOut(enc)
		}
	}
	b.WriteString("\r\n")
	return b.String()
}
