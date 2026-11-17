package api

import (
	"bytes"
	"io"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"mime"
	"net/http"
	netmail "net/mail"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	gomail "github.com/emersion/go-message/mail"

	"smgo/internal/config"
	"smgo/internal/smtpx"
)

// sendAttachment is one entry of the `attachments` param map (tempName -> meta).
type sendAttachment struct {
	Name     string `json:"name"`
	Inline   bool   `json:"inline"`
	CID      string `json:"cId"`
	Location string `json:"location"`
	Type     string `json:"type"`
}

type sendParams struct {
	From                string
	To, Cc, Bcc         []*netmail.Address
	ReplyTo             string
	Subject             string
	Plain, HTML         string
	SaveFolder          string
	MessageFolder       string
	MessageUID          uint32
	DraftInfo           []any
	InReplyTo           string
	References          string
	MarkAsImportant     bool
	ReadReceipt         bool
	RequireTLS          bool
	Attachments         map[string]sendAttachment
	Signed              string // browser OpenPGP.js/mailvelope pre-serialized part
	SignedBoundary      string
	Encrypted           string // browser OpenPGP.js armored payload
	Autocrypt           []any
}

func parseAddrs(s string) []*netmail.Address {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	list, _ := netmail.ParseAddressList(s)
	return list
}

func addrListString(list []*netmail.Address) string {
	parts := make([]string, 0, len(list))
	for _, a := range list {
		parts = append(parts, a.String())
	}
	return strings.Join(parts, ", ")
}

// hv mirrors MailSo Mime Header::initInputData (3.0.1 hardening): a header
// is one logical line; CR/LF/NUL in client-supplied values would let the
// value end its own header and start another (or the body), so they are
// replaced with a space — no caller can be relied on to have stripped them.
func hv(s string) string {
	if !strings.ContainsAny(s, "\r\n\x00") {
		return s
	}
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == 0 {
			return ' '
		}
		return r
	}, s))
}

// encodeSubject RFC2047 Q-encodes a non-ASCII subject.
func encodeSubject(s string) string {
	if s == "" || isASCII(s) {
		return s
	}
	var b strings.Builder
	// chunk to <=60 payload bytes per encoded word
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		b.WriteString("=?UTF-8?Q?")
		b.WriteString(cur.String())
		b.WriteString("?= ")
		cur.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ':
			cur.WriteByte('_')
		case c < '!' || c > '~' || c == '=' || c == '?' || c == '_':
			fmt.Fprintf(&cur, "=%02X", c)
		default:
			cur.WriteByte(c)
		}
		if cur.Len() >= 60 {
			flush()
		}
	}
	flush()
	return strings.TrimSuffix(b.String(), " ")
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 127 {
			return false
		}
	}
	return true
}

func normalizeCRLF(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

func parseSendParams(c *Ctx) *sendParams {
	p := &sendParams{
		From:            c.paramStr("from"),
		To:              parseAddrs(c.paramStr("to")),
		Cc:              parseAddrs(c.paramStr("cc")),
		Bcc:             parseAddrs(c.paramStr("bcc")),
		ReplyTo:         c.paramStr("replyTo"),
		Subject:         c.paramStr("subject"),
		Plain:           c.paramStr("plain"),
		HTML:            c.paramStr("html"),
		SaveFolder:      c.paramStr("saveFolder"),
		MessageFolder:   c.paramStr("messageFolder"),
		InReplyTo:       c.paramStr("inReplyTo"),
		References:      c.paramStr("references"),
		MarkAsImportant: c.paramInt("markAsImportant", 0) != 0,
		ReadReceipt:     c.paramInt("readReceiptRequest", 0) != 0,
		RequireTLS:      c.paramInt("requireTLS", 0) != 0,
		Attachments:     map[string]sendAttachment{},
	}
	if v := c.paramInt("messageUid", 0); v > 0 {
		p.MessageUID = uint32(v)
	}
	if di, ok := c.P["draftInfo"].([]any); ok {
		p.DraftInfo = di
	}
	p.Signed = c.paramStr("signed")
	p.SignedBoundary = c.paramStr("boundary")
	p.Encrypted = c.paramStr("encrypted")
	if ac, ok := c.P["autocrypt"].([]any); ok {
		p.Autocrypt = ac
	}
	if m, ok := c.P["attachments"].(map[string]any); ok {
		for k, v := range m {
			b, _ := json.Marshal(v)
			var a sendAttachment
			if json.Unmarshal(b, &a) == nil {
				p.Attachments[k] = a
			}
		}
	}
	return p
}

// buildMIME serializes the message. includeBcc controls whether the Bcc
// header is present (send copy: false, saved copy: true).
func (s *Server) buildMIME(acc *Account, p *sendParams, includeBcc bool) ([]byte, string, error) {
	var buf bytes.Buffer

	fromList := parseAddrs(p.From)
	if len(fromList) == 0 {
		fromList = []*netmail.Address{{Address: acc.Email, Name: acc.Name}}
	}
	fromStr := fromList[0].String()

	domain := "localhost"
	if i := strings.Index(fromList[0].Address, "@"); i >= 0 {
		domain = fromList[0].Address[i+1:]
	}
	msgID := fmt.Sprintf("<%d.%x@%s>", time.Now().UnixNano(), rand.Int63(), domain)

	var h gomail.Header
	h.Set("From", hv(fromStr))
	if len(p.To) > 0 {
		h.Set("To", addrListString(p.To))
	}
	if len(p.Cc) > 0 {
		h.Set("Cc", addrListString(p.Cc))
	}
	if includeBcc && len(p.Bcc) > 0 {
		h.Set("Bcc", addrListString(p.Bcc))
	}
	if p.ReplyTo != "" {
		h.Set("Reply-To", hv(p.ReplyTo))
	}
	h.Set("Subject", encodeSubject(hv(p.Subject)))
	h.Set("Date", time.Now().Format(time.RFC1123Z))
	h.Set("Message-ID", msgID)
	h.Set("MIME-Version", "1.0")
	if p.InReplyTo != "" {
		h.Set("In-Reply-To", hv(p.InReplyTo))
	}
	if p.References != "" {
		h.Set("References", hv(p.References))
	}
	if p.ReadReceipt && len(fromList) > 0 {
		h.Set("Disposition-Notification-To", fromList[0].Address)
	}
	if !p.RequireTLS {
		h.Set("TLS-Required", "No")
	}
	if p.MarkAsImportant {
		h.Set("Importance", "high")
		h.Set("X-Priority", "1")
	}
	if len(p.DraftInfo) == 3 {
		h.Set("Draft-Info", hv(fmt.Sprintf("%v,%v,%v", p.DraftInfo[0], p.DraftInfo[1], p.DraftInfo[2])))
	}
	// PHP SetAutocrypt: one Autocrypt header per entry
	for _, e := range p.Autocrypt {
		if m, ok := e.(map[string]any); ok {
			addr, _ := m["addr"].(string)
			keydata, _ := m["keydata"].(string)
			h.Add("Autocrypt", "addr="+hv(addr)+"; keydata="+hv(keydata))
		}
	}

	w, err := gomail.CreateWriter(&buf, h)
	if err != nil {
		return nil, "", err
	}

	mkInline := func(contentType string) gomail.InlineHeader {
		var ih gomail.InlineHeader
		ih.Set("Content-Type", contentType)
		return ih
	}

	if ct, body := clientCryptoRoot(p); ct != "" {
		// browser OpenPGP.js signed/encrypted payload replaces the body parts
		pw, err := w.CreateSingleInline(mkInline(ct))
		if err != nil {
			return nil, "", err
		}
		pw.Write([]byte(body))
		pw.Close()
	} else if p.HTML != "" {
		iw, err := w.CreateInline()
		if err != nil {
			return nil, "", err
		}
		plain := p.Plain
		if plain == "" {
			plain = htmlToPlain(p.HTML)
		}
		pw, err := iw.CreatePart(mkInline("text/plain; charset=utf-8"))
		if err != nil {
			return nil, "", err
		}
		pw.Write([]byte(normalizeCRLF(strings.TrimSpace(plain))))
		pw.Close()
		hw, err := iw.CreatePart(mkInline("text/html; charset=utf-8"))
		if err == nil {
			hw.Write([]byte(normalizeCRLF(strings.TrimSpace(p.HTML))))
			hw.Close()
		}
		iw.Close()
	} else {
		pw, err := w.CreateSingleInline(mkInline("text/plain; charset=utf-8"))
		if err != nil {
			return nil, "", err
		}
		pw.Write([]byte(normalizeCRLF(strings.TrimSpace(p.Plain))))
		pw.Close()
	}

	for tempName, att := range p.Attachments {
		data, err := s.readUpload(acc, tempName)
		if err != nil {
			continue
		}
		mt := att.Type
		if mt == "" {
			mt = "application/octet-stream"
		}
		fn := sanitizeFileName(att.Name)
		if att.Inline && att.CID != "" {
			var ih gomail.InlineHeader
			ih.Set("Content-Type", mt+`; filename="`+fn+`"`)
			ih.Set("Content-ID", "<"+strings.Trim(att.CID, "<>") + ">")
			iw, err := w.CreateSingleInline(ih)
			if err == nil {
				iw.Write(data)
				iw.Close()
			}
			continue
		}
		var ah gomail.AttachmentHeader
		ah.Set("Content-Type", mt+`; name="`+fn+`"`)
		ah.Set("Content-Disposition", `attachment; filename="`+fn+`"`)
		if att.Location != "" {
			ah.Set("Content-Location", att.Location)
		}
		aw, err := w.CreateAttachment(ah)
		if err == nil {
			aw.Write(data)
			aw.Close()
		}
	}

	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), msgID, nil
}

// htmlToPlain is a minimal HTML→text conversion for the alternative part.
var (
	reBrTag     = regexp.MustCompile(`(?is)<br\s*/?>`)
	rePEnd      = regexp.MustCompile(`(?is)</p>`)
	reDivEnd    = regexp.MustCompile(`(?is)</div>`)
	reStyle     = regexp.MustCompile(`(?is)<style.*?</style>`)
	reScript    = regexp.MustCompile(`(?is)<script.*?</script>`)
	reAnyTag    = regexp.MustCompile(`(?is)<[^>]+>`)
	reManyNL    = regexp.MustCompile(`\n{3,}`)
)

func htmlToPlain(html string) string {
	out := reStyle.ReplaceAllString(html, "")
	out = reScript.ReplaceAllString(out, "")
	out = reBrTag.ReplaceAllString(out, "\n")
	out = rePEnd.ReplaceAllString(out, "\n\n")
	out = reDivEnd.ReplaceAllString(out, "\n")
	out = reAnyTag.ReplaceAllString(out, "")
	out = strings.ReplaceAll(out, "&nbsp;", " ")
	out = strings.ReplaceAll(out, "&amp;", "&")
	out = strings.ReplaceAll(out, "&lt;", "<")
	out = strings.ReplaceAll(out, "&gt;", ">")
	out = strings.ReplaceAll(out, "&quot;", "\"")
	out = reManyNL.ReplaceAllString(out, "\n\n")
	return strings.TrimSpace(out)
}

func (s *Server) uploadsDir(acc *Account) string {
	return filepath.Join(acc.StoreDir, "files")
}

func (s *Server) readUpload(acc *Account, tempName string) ([]byte, error) {
	name := sanitizeFileName(tempName)
	return os.ReadFile(filepath.Join(s.uploadsDir(acc), name))
}

func (s *Server) deleteUploads(acc *Account) {
	dir := s.uploadsDir(acc)
	fs, _ := filepath.Glob(filepath.Join(dir, "upload-post-*"))
	for _, f := range fs {
		os.Remove(f)
	}
}

func (s *Server) smtpConn(dom *config.Domain) config.Conn {
	return s.applyHostOverride(dom.SMTP)
}

// DoSendMessage — Actions/Messages.php::DoSendMessage.
func (s *Server) DoSendMessage(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	dom := s.Domains.Resolve(acc.Email)
	if dom == nil {
		return nil, &APIError{NotifDomainNotAllowed, "Domain not allowed"}
	}
	p := parseSendParams(c)

	rcpts := []string{}
	for _, a := range append(append(append([]*netmail.Address{}, p.To...), p.Cc...), p.Bcc...) {
		rcpts = append(rcpts, a.Address)
	}
	if len(rcpts) == 0 {
		return nil, &APIError{NotifInvalidRecipients, "No recipients"}
	}

	sendMsg, _, err := s.buildMIME(acc, p, false)
	if err != nil {
		return nil, &APIError{NotifCantSendMessage, err.Error()}
	}
	if sendMsg, err = s.applyMessageCrypto(c, acc, sendMsg); err != nil {
		return nil, &APIError{NotifCantSendMessage, err.Error()}
	}

	smtpConn := s.smtpConn(dom)
	fromList := parseAddrs(p.From)
	envFrom := acc.Email
	if len(fromList) > 0 {
		envFrom = fromList[0].Address
	}
	user := acc.SmtpLogin
	if user == "" {
		user = imapLoginName(acc.Email, smtpConn)
	}
	if err := smtpx.Send(smtpConn, envFrom, rcpts, sendMsg, user, acc.Password, s.Cfg.VerifyCertificate); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "auth") {
			return nil, &APIError{NotifAuthError, err.Error()}
		}
		return nil, &APIError{NotifCantSendMessage, err.Error()}
	}

	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()

	// flags on the original message (answered/forwarded)
	if len(p.DraftInfo) == 3 {
		typ := strings.ToLower(fmt.Sprint(p.DraftInfo[0]))
		uid := uint32(toInt(p.DraftInfo[1]))
		folder := fmt.Sprint(p.DraftInfo[2])
		if uid > 0 && folder != "" {
			switch typ {
			case "reply", "reply-all":
				cl.StoreFlags(folder, []uint32{uid}, []string{`\Answered`}, nil)
			case "forward":
				cl.StoreFlags(folder, []uint32{uid}, []string{`$Forwarded`}, nil)
			}
		}
	}

	// save to Sent
	if p.SaveFolder != "" {
		saveMsg := sendMsg
		if len(p.Bcc) > 0 {
			if m, _, e := s.buildMIME(acc, p, true); e == nil {
				if m, e = s.applyMessageCrypto(c, acc, m); e == nil {
					saveMsg = m
				}
			}
		}
		if _, err := cl.Append(p.SaveFolder, saveMsg, []string{`\Seen`}); err != nil {
			sl := s.loadSettingsDir(acc.LocalDir, "settings_local")
			sent := str(sl, "SentFolder", "")
			ok := false
			if sent != "" && sent != p.SaveFolder {
				if _, err2 := cl.Append(sent, saveMsg, []string{`\Seen`}); err2 == nil {
					ok = true
				}
			}
			if !ok {
				return nil, &APIError{NotifCantSaveMessage, err.Error()}
			}
		}
	}

	// delete previous draft copy
	if p.MessageFolder != "" && p.MessageUID > 0 {
		cl.Delete(p.MessageFolder, []uint32{p.MessageUID})
	}

	// address book frec / contacts autosave (Messages.php IncFrec parity)
	if len(p.To) > 0 {
		toList := make([]string, 0, len(p.To))
		for _, a := range p.To {
			toList = append(toList, a.String())
		}
		s.incFrecAfterSend(acc, toList)
	}

	s.deleteUploads(acc)
	return true, nil
}

// DoSaveMessage — Actions/Messages.php::DoSaveMessage.
func (s *Server) DoSaveMessage(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	p := parseSendParams(c)
	if p.SaveFolder == "" {
		return nil, &APIError{NotifUnknownError, "no saveFolder"}
	}
	msg, _, err := s.buildMIME(acc, p, true)
	if err != nil {
		return nil, &APIError{NotifCantSaveMessage, err.Error()}
	}
	if msg, err = s.applyMessageCrypto(c, acc, msg); err != nil {
		return nil, &APIError{NotifCantSaveMessage, err.Error()}
	}
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	uid, err := cl.Append(p.SaveFolder, msg, []string{`\Seen`})
	if err != nil {
		return nil, &APIError{NotifCantSaveMessage, err.Error()}
	}
	if p.MessageFolder != "" && p.MessageUID > 0 {
		cl.Delete(p.MessageFolder, []uint32{p.MessageUID})
	}
	res := map[string]any{"folder": p.SaveFolder, "uid": uid}
	return res, nil
}

func toInt(v any) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case string:
		n, _ := strconv.Atoi(t)
		return n
	}
	return 0
}

// handleUpload — ServiceActions::ServiceUpload('Upload') + Actions::Upload.
func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	acc, err := cAccount(s, r)
	if err != nil {
		writeUploadErr(w, "auth")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeUploadErr(w, "parse")
		return
	}
	file, hdr, err := r.FormFile("uploader")
	if err != nil {
		writeUploadErr(w, "no file")
		return
	}
	defer file.Close()

	var buf bytes.Buffer
	// PHP Actions::Upload bounds the file by upload_max_filesize
	// (attachment_size_limit); without a cap a huge upload grows the buffer
	// unboundedly (OOM).
	limit := int64(s.Cfg.AttachmentSizeLimitMB) * 1024 * 1024
	if limit <= 0 {
		limit = 32 << 20
	}
	n, err := io.Copy(&buf, io.LimitReader(file, limit+1))
	if err != nil || n == 0 {
		writeUploadErr(w, "empty")
		return
	}
	if n > limit {
		writeUploadErr(w, "size")
		return
	}

	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	mt := mime.TypeByExtension(ext)
	if mt == "" {
		mt = "application/octet-stream"
	}
	sum := md5.Sum([]byte(hdr.Filename + buf.String()[:min(64, buf.Len())] + fmt.Sprint(time.Now().UnixNano())))
	savedName := "upload-post-" + hex.EncodeToString(sum[:]) + ext

	dir := s.uploadsDir(acc)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeUploadErr(w, "mkdir")
		return
	}
	if err := os.WriteFile(filepath.Join(dir, savedName), buf.Bytes(), 0o600); err != nil {
		writeUploadErr(w, "save")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"Result": map[string]any{
			"Attachment": map[string]any{
				"name":     hdr.Filename,
				"tempName": savedName,
				"mimeType": mt,
				"size":     buf.Len(),
			},
		},
		"ExceptionCode": 0,
		"Action":        "Upload",
		"epoch":         time.Now().Unix(),
	})
}

func writeUploadErr(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	code := 999
	_ = json.NewEncoder(w).Encode(map[string]any{
		"Result": false, "code": code, "message": msg,
		"ExceptionCode": 0, "Action": "Upload", "epoch": time.Now().Unix(),
	})
}
