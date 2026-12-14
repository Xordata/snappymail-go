package api

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/mail"
	"mime/quotedprintable"
	nettextproto "net/textproto"
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	gmessage "github.com/emersion/go-message"
	gtextproto "github.com/emersion/go-message/textproto"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"

)

// ---- helpers ----

var wordDec = &mime.WordDecoder{CharsetReader: func(s string, r io.Reader) (io.Reader, error) {
	if s == "" || s == "utf-8" || s == "us-ascii" || s == "ascii" {
		return r, nil
	}
	enc, err := htmlindex.Get(s)
	if err != nil {
		return nil, fmt.Errorf("unknown charset %q", s)
	}
	return transform.NewReader(r, enc.NewDecoder()), nil
}}

func dec2047(s string) string {
	if !strings.Contains(s, "=?") {
		return s
	}
	out, err := wordDec.DecodeHeader(s)
	if err != nil {
		return s
	}
	return out
}

func md5hex(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func emailJSON(a mail.Address) map[string]any {
	return map[string]any{
		"@Object":    "Object/Email",
		"name":       dec2047(a.Name),
		"email":      a.Address,
		"dkimStatus": "none",
	}
}

func emailCollectionJSON(addrs []*mail.Address) map[string]any {
	items := make([]any, 0, len(addrs))
	for _, a := range addrs {
		items = append(items, emailJSON(*a))
	}
	return map[string]any{
		"@Object":     "Collection/EmailCollection",
		"@Collection": items,
	}
}

// fromCollectionJSON sets per-address dkimStatus like PHP Message.php does.
func fromCollectionJSON(addrs []*mail.Address, auth map[string][]authResult) map[string]any {
	coll := emailCollectionJSON(addrs)
	if list, ok := coll["@Collection"].([]any); ok {
		for i, e := range list {
			if em, ok := e.(map[string]any); ok {
				em["dkimStatus"] = dkimStatusForFrom(fmt.Sprint(em["email"]), auth["dkim"])
				list[i] = em
			}
		}
	}
	return coll
}

// orEmpty ensures a JSON [] rather than null for auth arrays (PHP parity).
func orEmpty(a []authResult) []authResult {
	if a == nil {
		return []authResult{}
	}
	return a
}

func emptyAttachmentCollection() map[string]any {
	return map[string]any{"@Object": "Collection/AttachmentCollection", "@Collection": []any{}}
}

func orAttachmentCollection(m map[string]any) map[string]any {
	if m == nil {
		return emptyAttachmentCollection()
	}
	return m
}

func normalizeFlags(flags []string) []string {
	res := make([]string, 0, len(flags))
	seen := map[string]bool{}
	for _, f := range flags {
		lf := strings.ToLower(f)
		switch lf {
		case "$readreceipt":
			lf = "$mdnsent"
		case "$replied":
			lf = "\\answered"
		}
		if !seen[lf] {
			seen[lf] = true
			res = append(res, lf)
		}
	}
	return res
}

func parseUIDsParam(v any) []uint32 {
	var res []uint32
	switch t := v.(type) {
	case []any:
		for _, x := range t {
			if f, ok := x.(float64); ok {
				res = append(res, uint32(f))
			}
		}
	case string:
		for _, p := range strings.Split(t, ",") {
			if n, err := atoi(strings.TrimSpace(p)); err == nil {
				res = append(res, uint32(n))
			}
		}
	case float64:
		res = append(res, uint32(t))
	}
	return res
}

// ---- MessageList ----

type imapMsg struct {
	uid          uint32
	flags        []string
	headerDate   time.Time
	internalDate time.Time
	size         int64
	subject      string
	messageID    string
	inReplyTo    string
	from, to, cc []*mail.Address
	sender, replyTo, bcc []*mail.Address
	auth         map[string][]authResult
	attachColl   map[string]any
}

// ---- list attachments from BODYSTRUCTURE (PHP MailSo BodyStructure parity) ----

func bsIsTextPart(media string) bool {
	return media == "text/html" || media == "text/plain" || media == "text/x-amp-html"
}

func bsIsPgpEncryptedMultipart(bs *imap.BodyStructureMultiPart) bool {
	if bs.MediaType() != "multipart/encrypted" || len(bs.Children) != 2 || bs.Extended == nil {
		return false
	}
	if strings.ToLower(strings.TrimSpace(bs.Extended.Params["protocol"])) != "application/pgp-encrypted" {
		return false
	}
	c0, ok0 := bs.Children[0].(*imap.BodyStructureSinglePart)
	c1, ok1 := bs.Children[1].(*imap.BodyStructureSinglePart)
	return ok0 && ok1 && c0.MediaType() == "application/pgp-encrypted" && c1.MediaType() == "application/octet-stream"
}

func bsEstimatedSize(size uint32, encoding string) int64 {
	switch strings.ToLower(encoding) {
	case "base64":
		return int64(float64(size) * 0.75)
	case "quoted-printable":
		return int64(float64(size) * 0.44)
	}
	return int64(size)
}

// collectBSAttachments mirrors SearchAttachmentsParts: IsAttachment(part) &&
// !parentIsPgpEncrypted, where IsAttachment = disposition==attachment ||
// (!multipart && !text).
func collectBSAttachments(folder string, uid uint32, bs imap.BodyStructure, section string, parentPgp bool, out *[]any) {
	switch t := bs.(type) {
	case *imap.BodyStructureMultiPart:
		pgp := bsIsPgpEncryptedMultipart(t)
		for i, ch := range t.Children {
			sec := itoa(i + 1)
			if section != "" {
				sec = section + "." + itoa(i+1)
			}
			collectBSAttachments(folder, uid, ch, sec, parentPgp || pgp, out)
		}
	case *imap.BodyStructureSinglePart:
		if parentPgp {
			return
		}
		media := t.MediaType()
		disp := ""
		if d := t.Disposition(); d != nil {
			disp = strings.ToLower(d.Value)
		}
		if disp != "attachment" && bsIsTextPart(media) {
			return
		}
		fileName := ""
		if t.Extended != nil && t.Extended.Disposition != nil {
			fileName = t.Extended.Disposition.Params["filename"]
		}
		if fileName == "" {
			fileName = t.Params["name"]
		}
		location := ""
		if t.Extended != nil {
			location = t.Extended.Location
		}
		*out = append(*out, map[string]any{
			"@Object":         "Object/Attachment",
			"folder":          folder,
			"uid":             uid,
			"mimeIndex":       section,
			"mimeType":        media,
			"fileName":        sanitizeFileName(fileName),
			"estimatedSize":   bsEstimatedSize(t.Size, t.Encoding),
			"cId":             t.ID,
			"contentLocation": location,
			"isInline":        disp == "inline" || t.ID != "",
		})
	}
}

func attachmentCollectionJSON(folder string, uid uint32, bs imap.BodyStructure) map[string]any {
	out := []any{}
	if bs != nil {
		// top-level single part: PHP numbers it as "1" only in multipart context;
		// a bare single-part body has no separate attachment section.
		if _, isMP := bs.(*imap.BodyStructureMultiPart); isMP {
			collectBSAttachments(folder, uid, bs, "", false, &out)
		}
	}
	return map[string]any{"@Object": "Collection/AttachmentCollection", "@Collection": out}
}

func (m *imapMsg) date() int64 {
	if !m.headerDate.IsZero() {
		return m.headerDate.Unix()
	}
	return m.internalDate.Unix()
}

func (m *imapMsg) dateSource() string {
	if !m.headerDate.IsZero() {
		return "header"
	}
	return "internal"
}

func (s *Server) DoMessageList(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	if folder == "" {
		return nil, &APIError{NotifCantGetMessageList, "no folder"}
	}
	offset := c.paramInt("offset", 0)
	limit := c.paramInt("limit", 50)
	sortKey := strings.ToUpper(c.paramStr("sort"))
	searchRaw := strings.TrimSpace(c.paramStr("search"))

	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()

	hideDeleted := true
	if sl := s.loadSettingsDir(acc.LocalDir, "settings_local"); sl != nil {
		if v, ok := sl["HideDeleted"].(bool); ok {
			hideDeleted = v
		}
	}

	// PHP MailSo: search runs server-side as UID SEARCH with the
	// SearchCriterias DSL (adds UNDELETED itself when hideDeleted).
	var extra *imap.SearchCriteria
	hideForFetch := hideDeleted
	if searchRaw != "" {
		extra = buildSearchCriteria(searchRaw, hideDeleted, cl.HasCap)
		hideForFetch = false
	}

	bufs, sel, err := cl.FetchAllSearch(folder, hideForFetch, extra)
	if err != nil {
		return nil, &APIError{NotifCantGetMessageList, err.Error()}
	}

	msgs := make([]*imapMsg, 0, len(bufs))
	for _, b := range bufs {
		m := &imapMsg{uid: uint32(b.UID), size: b.RFC822Size, internalDate: b.InternalDate}
		for _, f := range b.Flags {
			m.flags = append(m.flags, string(f))
		}
		if b.Envelope != nil {
			m.subject = dec2047(b.Envelope.Subject)
			m.messageID = b.Envelope.MessageID
			m.inReplyTo = strings.Join(b.Envelope.InReplyTo, " ")
			if !b.Envelope.Date.IsZero() {
				m.headerDate = b.Envelope.Date
			}
			m.from = addresses(b.Envelope.From)
			m.to = addresses(b.Envelope.To)
			m.cc = addresses(b.Envelope.Cc)
			m.sender = addresses(b.Envelope.Sender)
			m.replyTo = addresses(b.Envelope.ReplyTo)
			m.bcc = addresses(b.Envelope.Bcc)
		}
		// RFC 8601 badges for list items (PHP MailClient fetches AR headers in lists too;
		// the SPA reads dkim/spf/dmarc from the list model when opening a message)
		if len(b.BodySection) > 0 && len(b.BodySection[0].Bytes) > 0 {
			if h, herr := nettextproto.NewReader(bufio.NewReader(bytes.NewReader(b.BodySection[0].Bytes))).ReadMIMEHeader(); herr == nil {
				m.auth = authStatuses(h.Values("Authentication-Results"),
					h.Values("X-DKIM-Authentication-Results"), s.Cfg.TrustedAuthservIDs)
			}
		}
		if b.BodyStructure != nil {
			m.attachColl = attachmentCollectionJSON(folder, m.uid, b.BodyStructure)
		}
		msgs = append(msgs, m)
	}

	sortMessages(msgs, sortKey)

	total := len(msgs)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if limit <= 0 || end > total {
		end = total
	}
	page := msgs[offset:end]

	coll := make([]any, 0, len(page))
	for _, m := range page {
		coll = append(coll, messageListItemJSON(folder, m))
	}

	st, _ := cl.Status(folder)
	folderInfo := map[string]any{
		"id": nil, "name": folder,
		"uidNext": uint32(sel.UIDNext), "uidValidity": sel.UIDValidity,
		"totalEmails": sel.NumMessages, "unreadEmails": uint32(0),
	}
	if st != nil {
		folderInfo["unreadEmails"] = st.Unseen
		folderInfo["totalEmails"] = st.Total
	}

	return map[string]any{
		"@Object":      "Collection/MessageCollection",
		"@Collection":  coll,
		"totalEmails":  total,
		"totalThreads": total,
		"threadUid":    nil,
		"newMessages":  []any{},
		"offset":       offset,
		"limit":        limit,
		"search":       c.paramStr("search"),
		"sort":         c.paramStr("sort"),
		"limited":      false,
		"folder":       folderInfo,
	}, nil
}

func addresses(addrs []imap.Address) []*mail.Address {
	res := make([]*mail.Address, 0, len(addrs))
	for _, a := range addrs {
		email := a.Mailbox
		if a.Host != "" {
			email += "@" + a.Host
		}
		res = append(res, &mail.Address{Name: a.Name, Address: email})
	}
	return res
}

func addrsStr(addrs []*mail.Address) string {
	var sb strings.Builder
	for _, a := range addrs {
		sb.WriteString(a.Address)
		sb.WriteByte(' ')
	}
	return sb.String()
}

func messageListItemJSON(folder string, m *imapMsg) map[string]any {
	return map[string]any{
		"@Object":             "Object/Message",
		"folder":              folder,
		"uid":                 m.uid,
		"hash":                md5hex(folder + itoa(int(m.uid))),
		"subject":             strings.TrimSpace(m.subject),
		"encrypted":           false,
		"messageId":           m.messageID,
		"spamScore":           0,
		"spamResult":          nil,
		"isSpam":              false,
		"dateTimestamp":       m.date(),
		"dateTimestampSource": m.dateSource(),
		"from":                fromCollectionJSON(m.from, m.auth),
		"replyTo":             emailCollectionJSON(m.replyTo),
		"to":                  emailCollectionJSON(m.to),
		"cc":                  emailCollectionJSON(m.cc),
		"bcc":                 emailCollectionJSON(m.bcc),
		"sender":              emailCollectionJSON(m.sender),
		"deliveredTo":         nil,
		"readReceipt":         nil,
		"attachments":         orAttachmentCollection(m.attachColl),
		"spf":                 orEmpty(m.auth["spf"]),
		"dkim":                orEmpty(m.auth["dkim"]),
		"dmarc":               orEmpty(m.auth["dmarc"]),
		"localDelivery":       false,
		"flags":               normalizeFlags(m.flags),
		"inReplyTo":           m.inReplyTo,
		"id":                  nil,
		"size":                m.size,
		"preview":             nil,
		"headers":             nil,
	}
}

func sortMessages(msgs []*imapMsg, key string) {
	if key == "" {
		key = "DATEDESC"
	}
	less := func(a, b *imapMsg) bool { return a.date() > b.date() }
	switch key {
	case "DATEASC":
		less = func(a, b *imapMsg) bool { return a.date() < b.date() }
	case "ARRIVALASC":
		less = func(a, b *imapMsg) bool { return a.internalDate.Before(b.internalDate) }
	case "ARRIVALDESC":
		less = func(a, b *imapMsg) bool { return a.internalDate.After(b.internalDate) }
	case "SUBJECTASC":
		less = func(a, b *imapMsg) bool { return strings.ToLower(a.subject) < strings.ToLower(b.subject) }
	case "SUBJECTDESC":
		less = func(a, b *imapMsg) bool { return strings.ToLower(a.subject) > strings.ToLower(b.subject) }
	case "FROMASC":
		less = func(a, b *imapMsg) bool { return addrsStr(a.from) < addrsStr(b.from) }
	case "FROMDESC":
		less = func(a, b *imapMsg) bool { return addrsStr(a.from) > addrsStr(b.from) }
	case "TOASC":
		less = func(a, b *imapMsg) bool { return addrsStr(a.to) < addrsStr(b.to) }
	case "TODESC":
		less = func(a, b *imapMsg) bool { return addrsStr(a.to) > addrsStr(b.to) }
	case "SIZEASC":
		less = func(a, b *imapMsg) bool { return a.size < b.size }
	case "SIZEDESC":
		less = func(a, b *imapMsg) bool { return a.size > b.size }
	}
	sort.SliceStable(msgs, func(i, j int) bool { return less(msgs[i], msgs[j]) })
}

// ---- Message (full view) ----

type mimePart struct {
	section     string
	media       string
	header      gtextproto.Header
	body        []byte
	disposition string
	filename    string
	cid         string
}

// walkParts recursively enumerates leaf MIME parts with IMAP section numbers.
func walkParts(h gtextproto.Header, body io.Reader, prefix string, out *[]mimePart) error {
	mh := gmessage.Header{Header: h}
	mt, params, _ := mh.ContentType()
	if mt == "" {
		mt = "text/plain"
	}

	if strings.HasPrefix(mt, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return nil
		}
		mr := gtextproto.NewMultipartReader(body, boundary)
		i := 1
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			sec := itoa(i)
			if prefix != "" {
				sec = prefix + "." + itoa(i)
			}
			if err := walkParts(p.Header, p, sec, out); err != nil {
				return err
			}
			i++
		}
		return nil
	}

	raw, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	raw = decodeCTE(raw, h.Get("Content-Transfer-Encoding"))
	if strings.HasPrefix(mt, "text/") {
		raw = decodeCharset(raw, params["charset"])
	}

	disp, dparams, _ := mh.ContentDisposition()
	cid := strings.Trim(mh.Get("Content-ID"), "<>")

	*out = append(*out, mimePart{
		section: prefix, media: mt, header: h, body: raw,
		disposition: disp, filename: pickFilename(dparams, params), cid: cid,
	})
	return nil
}

func pickFilename(dparams, cparams map[string]string) string {
	if v := dparams["filename"]; v != "" {
		return v
	}
	if v := cparams["name"]; v != "" {
		return v
	}
	return ""
}

func decodeCTE(raw []byte, enc string) []byte {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "base64":
		clean := make([]byte, 0, len(raw))
		for _, b := range raw {
			if b != '\r' && b != '\n' && b != ' ' && b != '\t' {
				clean = append(clean, b)
			}
		}
		out, err := base64.StdEncoding.DecodeString(string(clean))
		if err == nil {
			return out
		}
		out, err = base64.RawStdEncoding.DecodeString(string(clean))
		if err == nil {
			return out
		}
	case "quoted-printable":
		out, err := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(raw)))
		if err == nil {
			return out
		}
	}
	return raw
}

func decodeCharset(body []byte, cs string) []byte {
	cs = strings.ToLower(strings.TrimSpace(cs))
	if cs == "" || cs == "utf-8" || cs == "us-ascii" || cs == "ascii" {
		return body
	}
	enc, err := htmlindex.Get(cs)
	if err != nil {
		return body
	}
	out, _, err := transform.Bytes(enc.NewDecoder(), body)
	if err != nil {
		return body
	}
	return out
}

// headerCollection serializes the top-level header block into the PHP wire
// shape: {"@Object":"Collection/MimeHeaderCollection","@Collection":
// [{"@Object":"Object/MimeHeader","name":...,"value":...}]}, wire order
// preserved (PHP HeaderCollection is an ordered list). The 3.3.1 frontend
// reads List-Unsubscribe/List-Unsubscribe-Post/X-Virus via valueByName on
// this collection — a plain map would revive as empty and hide the
// unsubscribe button. (PHP also emits per-header `parameters`; the frontend
// never reads them here, so they are omitted.)
func headerCollection(raw []byte) map[string]any {
	type hd struct {
		Object string `json:"@Object"`
		Name   string `json:"name"`
		Value  string `json:"value"`
	}
	list := []hd{}
	rest := raw
	for {
		var line []byte
		if i := bytes.Index(rest, []byte("\r\n")); i >= 0 {
			line, rest = rest[:i], rest[i+2:]
		} else {
			line, rest = rest, nil
		}
		if len(line) == 0 {
			break
		}
		if (line[0] == ' ' || line[0] == '\t') && len(list) > 0 {
			list[len(list)-1].Value += " " + strings.TrimSpace(string(line))
			continue
		}
		if c := bytes.IndexByte(line, ':'); c > 0 {
			list = append(list, hd{"Object/MimeHeader", string(line[:c]), strings.TrimSpace(string(line[c+1:]))})
		}
	}
	return map[string]any{
		"@Object":     "Collection/MimeHeaderCollection",
		"@Collection": list,
	}
}

func (s *Server) DoMessage(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	uid := uint32(c.paramInt("uid", 0))
	if rk := c.paramStr("RawKey"); rk != "" {
		vals := decodeRawKey(rk)
		if vals != nil {
			if f, ok := vals["folder"].(string); ok && f != "" {
				folder = f
			}
			if u := rawKeyUID(vals["uid"]); u != 0 {
				uid = u
			}
		}
	}
	if folder == "" || uid == 0 {
		return nil, &APIError{NotifCantGetMessage, "no message ref"}
	}

	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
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
		return nil, &APIError{NotifCantGetMessage, "empty body"}
	}

	// top-level header
	br := bufio.NewReader(bytes.NewReader(raw))
	mh, err := nettextproto.NewReader(br).ReadMIMEHeader()
	if err != nil {
		return nil, &APIError{NotifCantGetMessage, "header: " + err.Error()}
	}
	body := make([]byte, 0, len(raw))
	// remaining reader is the body
	body, _ = io.ReadAll(br)

	th := gtextproto.HeaderFromMap(map[string][]string(mh))

	var parts []mimePart
	_ = walkParts(th, bytes.NewReader(body), "", &parts)
	cryptoTree := buildCryptoTree(th, bytes.NewReader(body), "")
	pgpKids := make(map[string]bool)
	markPgpChildSections(cryptoTree, pgpKids)

	var htmlBody, plainBody *string
	attachments := make([]any, 0)
	for _, p := range parts {
		inlineDisp := p.disposition == "" || p.disposition == "inline"
		switch {
		case p.media == "text/html" && inlineDisp && p.filename == "" && htmlBody == nil:
			t := string(p.body)
			htmlBody = &t
		case p.media == "text/plain" && inlineDisp && p.filename == "" && plainBody == nil:
			t := string(p.body)
			plainBody = &t
		default:
			// MailSo SearchAttachmentsParts: children of a pgp-encrypted
			// multipart/encrypted are never listed as attachments.
			if pgpKids[p.section] {
				continue
			}
			isInline := p.disposition == "inline" || p.cid != ""
			attachments = append(attachments, map[string]any{
				"@Object":         "Object/Attachment",
				"folder":          folder,
				"uid":             uid,
				"mimeIndex":       p.section,
				"mimeType":        p.media,
				"fileName":        sanitizeFileName(p.filename),
				"estimatedSize":   int64(len(p.body)),
				"cId":             p.cid,
				"contentLocation": "",
				"isInline":        isInline,
			})
		}
	}

	flags := make([]string, 0)
	for _, f := range buf.Flags {
		flags = append(flags, string(f))
	}

	headers := headerCollection(raw)

	subject, messageID, inReplyTo := dec2047(mh.Get("Subject")), mh.Get("Message-ID"), mh.Get("In-Reply-To")
	var from, to, cc, bcc, sender, replyTo []*mail.Address
	from, _ = mail.ParseAddressList(mh.Get("From"))
	to, _ = mail.ParseAddressList(mh.Get("To"))
	cc, _ = mail.ParseAddressList(mh.Get("Cc"))
	bcc, _ = mail.ParseAddressList(mh.Get("Bcc"))
	sender, _ = mail.ParseAddressList(mh.Get("Sender"))
	replyTo, _ = mail.ParseAddressList(mh.Get("Reply-To"))

	ts := buf.InternalDate.Unix()
	src := "internal"
	if buf.Envelope != nil && !buf.Envelope.Date.IsZero() {
		ts = buf.Envelope.Date.Unix()
		src = "header"
	}

	// RFC 8601 auth badges (PHP Message.php: AuthStatuses + From dkimStatus)
	auth := authStatuses(mh.Values("Authentication-Results"),
		mh.Values("X-DKIM-Authentication-Results"), s.Cfg.TrustedAuthservIDs)
	fromColl := fromCollectionJSON(from, auth)

	res := map[string]any{
		"@Object":             "Object/Message",
		"folder":              folder,
		"uid":                 uid,
		"hash":                md5hex(folder + itoa(int(uid))),
		"subject":             strings.TrimSpace(subject),
		"encrypted":           strings.HasPrefix(mh.Get("Content-Type"), "multipart/encrypted"),
		"messageId":           messageID,
		"spamScore":           0,
		"spamResult":          nil,
		"isSpam":              false,
		"dateTimestamp":       ts,
		"dateTimestampSource": src,
		"from":                fromColl,
		"replyTo":             emailCollectionJSON(replyTo),
		"to":                  emailCollectionJSON(to),
		"cc":                  emailCollectionJSON(cc),
		"bcc":                 emailCollectionJSON(bcc),
		"sender":              emailCollectionJSON(sender),
		"deliveredTo":         nil,
		"readReceipt":         nil,
		"attachments": map[string]any{
			"@Object":     "Collection/AttachmentCollection",
			"@Collection": attachments,
		},
		"spf":                 orEmpty(auth["spf"]),
		"dkim":                orEmpty(auth["dkim"]),
		"dmarc":               orEmpty(auth["dmarc"]),
		"localDelivery": false,
		"flags":         normalizeFlags(flags),
		"inReplyTo":     inReplyTo,
		"id":            nil,
		"size":          buf.RFC822Size,
		"preview":       nil,
		"headers":       headers,
	}
	if htmlBody != nil {
		res["html"] = *htmlBody
	}
	if plainBody != nil {
		res["plain"] = *plainBody
	}
	if refs := mh.Get("References"); refs != "" {
		res["references"] = refs
	}

	// Crypto part detection (MailSo Mail/Message.php body-structure block):
	// pgpEncrypted/pgpSigned/smimeEncrypted/smimeSigned JSON fields drive the
	// frontend decrypt/verify flows.
	micAlg := ""
	if _, prm, cerr := (&gmessage.Header{Header: th}).ContentType(); cerr == nil {
		micAlg = prm["micalg"]
	}
	cp := &cryptoParts{}
	detectCryptoParts(cryptoTree, micAlg, cp)
	if cp.pgpEncrypted != nil {
		res["pgpEncrypted"] = cp.pgpEncrypted
	}
	if cp.pgpSigned != nil {
		res["pgpSigned"] = cp.pgpSigned
	}
	if cp.smimeEncrypted != nil {
		res["smimeEncrypted"] = cp.smimeEncrypted
	}
	if cp.smimeSigned != nil {
		// PHP DoMessage: opaque (non-detached) signatures are always verified
		// server-side so the frontend can render the extracted body
		// (auto_verify_signatures=Off in prod skips the detached case).
		if det, ok := cp.smimeSigned["detached"].(bool); ok && !det {
			partId, _ := cp.smimeSigned["partId"].(string)
			if sBody, ferr := fetchSmimePartBody(s, acc, folder, uid, partId); ferr == nil {
				if sm, serr := s.smimeStore(c); serr == nil {
					if vBody, success, verr := sm.Verify(sBody, true); verr == nil {
						cp.smimeSigned["body"] = vBody
						cp.smimeSigned["success"] = success
					}
				}
			}
		}
		res["smimeSigned"] = cp.smimeSigned
	}
	res["encrypted"] = strings.HasPrefix(mh.Get("Content-Type"), "multipart/encrypted") ||
		cp.pgpEncrypted != nil || cp.smimeEncrypted != nil
	return res, nil
}

// ---------------------------------------------------------------- crypto detect

type cryptoParts struct {
	pgpEncrypted   map[string]any
	pgpSigned      map[string]any
	smimeEncrypted map[string]any
	smimeSigned    map[string]any
}

func isPkcs7Mime(mt string) bool {
	return mt == "application/pkcs7-mime" || mt == "application/x-pkcs7-mime"
}

func isPkcs7Signature(mt string) bool {
	return mt == "application/pkcs7-signature" || mt == "application/x-pkcs7-signature"
}

type cryptoNode struct {
	section string
	media   string
	params  map[string]string
	kids    []cryptoNode
}

func buildCryptoTree(h gtextproto.Header, body io.Reader, prefix string) cryptoNode {
	mh := gmessage.Header{Header: h}
	mt, params, _ := mh.ContentType()
	if mt == "" {
		mt = "text/plain"
	}
	n := cryptoNode{section: prefix, media: strings.ToLower(strings.TrimSpace(mt)), params: params}
	if strings.HasPrefix(n.media, "multipart/") && params["boundary"] != "" {
		mr := gtextproto.NewMultipartReader(body, params["boundary"])
		i := 1
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			sec := itoa(i)
			if prefix != "" {
				sec = prefix + "." + sec
			}
			raw, _ := io.ReadAll(p)
			n.kids = append(n.kids, buildCryptoTree(p.Header, bytes.NewReader(raw), sec))
			i++
		}
	}
	return n
}

// isPgpEncryptedNode — MailSo BodyStructure::isPgpEncrypted predicate.
func isPgpEncryptedNode(n cryptoNode) bool {
	return n.media == "multipart/encrypted" &&
		strings.EqualFold(strings.TrimSpace(n.params["protocol"]), "application/pgp-encrypted") &&
		len(n.kids) == 2 &&
		n.kids[0].media == "application/pgp-encrypted" &&
		n.kids[1].media == "application/octet-stream"
}

// markPgpChildSections collects sections of children of pgp-encrypted
// multiparts (MailSo SearchAttachmentsParts skips them).
func markPgpChildSections(n cryptoNode, set map[string]bool) {
	if isPgpEncryptedNode(n) {
		for _, k := range n.kids {
			set[k.section] = true
		}
	}
	for _, k := range n.kids {
		markPgpChildSections(k, set)
	}
}

func detectCryptoParts(n cryptoNode, micAlg string, cp *cryptoParts) {
	switch n.media {
	case "multipart/encrypted":
		// MailSo BodyStructure::isPgpEncrypted
		if isPgpEncryptedNode(n) {
			cp.pgpEncrypted = map[string]any{"partId": n.kids[1].section}
		}
	case "multipart/signed":
		proto := strings.ToLower(strings.TrimSpace(n.params["protocol"]))
		// MailSo takes micalg from the multipart/signed part itself
		// (root header block value only valid when signed part IS the root).
		mic := n.params["micalg"]
		if mic == "" {
			mic = micAlg
		}
		switch {
		case proto == "application/pgp-signature" && len(n.kids) == 2 &&
			n.kids[1].media == "application/pgp-signature":
			cp.pgpSigned = map[string]any{
				"partId": n.kids[0].section, "sigPartId": n.kids[1].section, "micAlg": mic,
			}
		case isPkcs7Signature(proto) && len(n.kids) == 2 && isPkcs7Signature(n.kids[1].media):
			cp.smimeSigned = map[string]any{
				"partId": n.section, "sigPartId": n.kids[1].section,
				"micAlg": mic, "detached": true,
			}
		}
	}
	if isPkcs7Mime(n.media) {
		st := strings.ToLower(strings.TrimSpace(n.params["smime-type"]))
		switch st {
		case "enveloped-data", "authenveloped-data":
			cp.smimeEncrypted = map[string]any{"partId": n.section}
		case "signed-data":
			cp.smimeSigned = map[string]any{"partId": n.section, "micAlg": micAlg, "detached": false}
		}
	}
	for _, k := range n.kids {
		detectCryptoParts(k, micAlg, cp)
	}
}

func sanitizeFileName(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// ---- flags / delete / move / copy ----

func (s *Server) flagAction(c *Ctx, set []string) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	uids := parseUIDsParam(c.P["uids"])
	action := c.paramInt("setAction", 1)
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	add, del := set, []string(nil)
	if action == 0 {
		add, del = nil, set
	}
	if err := cl.StoreFlags(folder, uids, add, del); err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return true, nil
}

func (s *Server) DoMessageSetSeen(c *Ctx) (any, error) {
	return s.flagAction(c, []string{"\\Seen"})
}

func (s *Server) DoMessageSetFlagged(c *Ctx) (any, error) {
	return s.flagAction(c, []string{"\\Flagged"})
}

func (s *Server) DoMessageSetDeleted(c *Ctx) (any, error) {
	return s.flagAction(c, []string{"\\Deleted"})
}

func (s *Server) DoMessageDelete(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	folder := c.paramStr("folder")
	uids := parseUIDsParam(c.P["uids"])
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	uidNext, err := cl.Delete(folder, uids)
	if err != nil {
		return nil, &APIError{NotifCantDeleteMessage, err.Error()}
	}
	return map[string]any{"uidNext": uidNext}, nil
}

func (s *Server) DoMessageMove(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	from := c.paramStr("fromFolder")
	to := c.paramStr("toFolder")
	uids := parseUIDsParam(c.P["uids"])
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	uidNext, err := cl.Move(from, to, uids)
	if err != nil {
		return nil, &APIError{NotifCantMoveMessage, err.Error()}
	}
	return map[string]any{"uidNext": uidNext}, nil
}

func (s *Server) DoMessageCopy(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	from := c.paramStr("fromFolder")
	to := c.paramStr("toFolder")
	uids := parseUIDsParam(c.P["uids"])
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return nil, err
	}
	defer cl.Close()
	if err := cl.Copy(from, to, uids); err != nil {
		return nil, &APIError{NotifCantCopyMessage, err.Error()}
	}
	return true, nil
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	n := len(b)
	for i > 0 {
		n--
		b[n] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		n--
		b[n] = '-'
	}
	return string(b[n:])
}
