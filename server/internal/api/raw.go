package api

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	nettextproto "net/textproto"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	gtextproto "github.com/emersion/go-message/textproto"

	"smgo/internal/imapx"
)

// encodeRawKey mirrors Actions::encodeRawKey: urlsafe base64 of JSON object.
func encodeRawKey(values map[string]any) string {
	b, _ := json.Marshal(values)
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeRawKey mirrors Actions::decodeRawKey: JSON object with keys
// folder, uid, mimeIndex, mimeType, fileName, accountHash, fileHash.
func decodeRawKey(rawKey string) map[string]any {
	if rawKey == "" {
		return nil
	}
	b, err := base64.URLEncoding.DecodeString(rawKey)
	if err != nil {
		b, err = base64.RawURLEncoding.DecodeString(rawKey)
		if err != nil {
			b, err = base64.StdEncoding.DecodeString(rawKey)
			if err != nil {
				return nil
			}
		}
	}
	var vals map[string]any
	if json.Unmarshal(b, &vals) == nil {
		return vals
	}
	// Some actions (Message) use positional arrays: [folder, uid, threads, accountHash].
	var arr []any
	if json.Unmarshal(b, &arr) == nil {
		vals = map[string]any{}
		if len(arr) > 0 {
			vals["folder"] = arr[0]
		}
		if len(arr) > 1 {
			vals["uid"] = arr[1]
		}
		if len(arr) > 3 {
			vals["accountHash"] = arr[3]
		}
		return vals
	}
	return nil
}

// rawKeyUID extracts uid from a decoded rawKey value (JSON number or string).
func rawKeyUID(v any) uint32 {
	switch t := v.(type) {
	case float64:
		if t < 1 || t > 4294967295 {
			return 0
		}
		return uint32(t)
	case string:
		var n uint64
		for _, c := range t {
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + uint64(c-'0')
		}
		return uint32(n)
	}
	return 0
}

// RawDispatch serves ?/Raw/&q[]=/0/<Action>/&q[]=<RawKey> (segs: Raw,0,Action,Key).
// Mirrors RainLoop Actions\Raw trait (rawSmart / RawViewAsPlain).
func (s *Server) RawDispatch(w http.ResponseWriter, r *http.Request, segs []string) {
	acc, err := cAccount(s, r)
	if err != nil {
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	if len(segs) < 4 {
		// Keyless raw actions (contacts export): ?/Raw/&q[]=/0/ContactsVcf
		if len(segs) == 3 {
			switch strings.ToLower(segs[2]) {
			case "contactsvcf":
				s.exportContacts(w, r, acc, "vcf")
				return
			case "contactscsv":
				s.exportContacts(w, r, acc, "csv")
				return
			}
		}
		http.NotFound(w, r)
		return
	}
	action := strings.ToLower(segs[2])
	if action == "userbackground" {
		// Raw/UserBackground/<hash>: key is the settings hash, not a rawKey
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; style-src 'self' 'unsafe-inline'")
		if !s.rawUserBackground(w, acc) {
			http.NotFound(w, r)
		}
		return
	}
	vals := decodeRawKey(segs[3])
	if vals == nil {
		http.NotFound(w, r)
		return
	}
	// PHP: accountHash must match the current account (Account::Hash).
	if h, _ := vals["accountHash"].(string); h == "" || h != acc.Hash {
		http.Error(w, "hash", http.StatusForbidden)
		return
	}
	mimeTypeIn, _ := vals["mimeType"].(string)
	fileNameIn, _ := vals["fileName"].(string)
	mimeIndex, _ := vals["mimeIndex"].(string)

	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'none'; child-src 'none'; form-action 'none'; base-uri 'none'; img-src 'self' data:; media-src 'self'; style-src 'self' 'unsafe-inline'; object-src 'self'")

	// fileHash branch: zipped attachments produced by AttachmentsActions.
	if fileHash, _ := vals["fileHash"].(string); fileHash != "" {
		if strings.ContainsAny(fileHash, `/\`) {
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(s.uploadsDir(acc), fileHash))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		name := clearFileName(fileNameIn, mimeTypeIn, mimeIndex)
		media := mimeTypeIn
		if media == "" {
			media = mime.TypeByExtension(ext(fileNameIn))
		}
		if media == "" {
			media = "application/octet-stream"
		}
		if ext(fileNameIn) == ".pdf" {
			media = "application/pdf"
		}
		w.Header().Set("Content-Type", media)
		w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
		w.Header().Set("Accept-Ranges", "none")
		w.Header().Set("Content-Transfer-Encoding", "binary")
		w.Header().Set("Content-Length", itoa(len(data)))
		w.Write(data)
		return
	}

	folder, _ := vals["folder"].(string)
	uid := rawKeyUID(vals["uid"])
	if folder == "" || uid == 0 {
		http.NotFound(w, r)
		return
	}

	cl, _, err := s.dialAccount(acc)
	if err != nil {
		http.Error(w, "imap", http.StatusBadGateway)
		return
	}
	defer cl.Close()

	body, media, filename, err := s.fetchPart(cl, folder, uid, mimeIndex)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	if action == "viewasplain" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Length", itoa(len(body)))
		w.Write(body)
		return
	}

	// PHP rawSmart: fileName/mimeType from the key override the part's own values.
	name := fileNameIn
	if name == "" {
		name = filename
	}
	mediaOut := mimeTypeIn
	if mediaOut == "" {
		mediaOut = media
	}
	if ext(name) == ".pdf" {
		mediaOut = "application/pdf" // https://github.com/the-djmaze/snappymail/issues/144
	}
	if mediaOut == "" {
		mediaOut = mime.TypeByExtension(ext(name))
	}
	if mediaOut == "" {
		mediaOut = "application/octet-stream"
	}
	if action == "viewthumbnail" {
		thumb, terr := makeThumbnail(body)
		if terr != nil {
			http.Error(w, terr.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Disposition",
			contentDisposition("inline", clearFileName(name, mediaOut, mimeIndex)+"_thumb60x60.png"))
		w.Header().Set("Content-Length", itoa(len(thumb)))
		w.Write(thumb)
		return
	}
	disposition := "inline"
	if action == "download" {
		disposition = "attachment"
	}
	// GHSA hardening (Raw::inlineContentType): types outside the whitelist are
	// forced to a download; other text/* is downgraded to text/plain so an
	// HTML attachment shows its source instead of rendering on this origin.
	if disposition == "inline" {
		if ct, ok := inlineContentType(mediaOut); ok {
			mediaOut = ct
		} else {
			disposition = "attachment"
			mediaOut = "application/octet-stream"
		}
	}
	// https://github.com/the-djmaze/snappymail/security/advisories/GHSA-cjq6-6gwv-qxjj
	if mediaOut == "image/svg+xml" || ext(name) == ".svg" {
		body = bytes.ReplaceAll(body, []byte("foreignObject"), []byte("foreign-Object"))
	}
	name = clearFileName(name, mediaOut, mimeIndex)
	w.Header().Set("Content-Type", mediaOut)
	w.Header().Set("Content-Disposition", contentDisposition(disposition, name))
	w.Header().Set("Content-Transfer-Encoding", "binary")
	// ServeContent gives us Range/206 support (video/audio seeking parity).
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

func ext(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return strings.ToLower(name[i:])
	}
	return ""
}

// avTypeRe mirrors PHP preg '#^(audio|video)/[a-z0-9.+-]+$#'.
var avTypeRe = regexp.MustCompile(`^(audio|video)/[a-z0-9.+-]+$`)

// inlineContentType mirrors Raw::inlineContentType (GHSA hardening): only a
// few types are shown inline as declared; any other text/* is downgraded to
// text/plain (an HTML attachment shows its source instead of rendering as a
// page on this origin); anything else must be a download (ok=false).
func inlineContentType(s string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(strings.SplitN(s, ";", 2)[0]))
	switch t {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif",
		"image/bmp", "application/pdf", "text/plain":
		return t, true
	}
	if avTypeRe.MatchString(t) {
		return t, true
	}
	if strings.HasPrefix(t, "text/") {
		return "text/plain", true
	}
	return "", false
}

var (
	dotsRe   = regexp.MustCompile(`[.]+`)
	spacesRe = regexp.MustCompile(`[\s]+`)
	// secureFnRe mirrors MailSo Utils::SecureFileName '#[|\\?*<":>+[\]/&\pC]#su'.
	secureFnRe = regexp.MustCompile(`[|\\?*<":>+[\]/&\pC]`)
)

// clearFileName mirrors Raw::clearFileName + StripSpaces/Utf8Clear/SecureFileName.
func clearFileName(name, contentType, mimeIndex string) string {
	if name == "" {
		src := mimeIndex + "." + contentType
		var sb strings.Builder
		for i := 0; i < len(src); i++ {
			c := src[i]
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
				sb.WriteByte(c)
			} else {
				sb.WriteByte('.')
			}
		}
		name = sb.String()
	}
	name = spacesRe.ReplaceAllString(dotsRe.ReplaceAllString(name, "."), " ")
	name = strings.TrimSpace(name)
	e := ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		e = strings.ToLower(name[i+1:])
	}
	const maxLen = 250
	if maxLen < len(name)-len(e) {
		name = name[:maxLen]
		if e != "" {
			name += "." + e
		}
	}
	return secureFnRe.ReplaceAllString(strings.ToValidUTF8(name, ""), "-")
}

// contentDisposition mirrors MailSo Http::setContentDisposition: ASCII names
// quoted, non-ASCII via RFC 5987 filename*=utf-8''.
func contentDisposition(disposition, filename string) string {
	ascii := true
	for i := 0; i < len(filename); i++ {
		if filename[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return disposition + `; filename="` + filename + `"`
	}
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString(disposition)
	b.WriteString("; filename*=utf-8''")
	for i := 0; i < len(filename); i++ {
		c := filename[i]
		if c < 0x80 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '.' || c == '_' || c == '~') {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0F])
		}
	}
	return b.String()
}

func (s *Server) fetchPart(cl *imapx.Client, folder string, uid uint32, section string) ([]byte, string, string, error) {
	buf, err := cl.FetchRaw(folder, uid)
	if err != nil {
		return nil, "", "", err
	}
	var raw []byte
	for _, bs := range buf.BodySection {
		raw = bs.Bytes
		break
	}
	if raw == nil {
		return nil, "", "", errNoPart
	}
	if section == "" {
		return raw, "message/rfc822", "", nil
	}

	br := bufio.NewReader(bytes.NewReader(raw))
	mh, err := nettextproto.NewReader(br).ReadMIMEHeader()
	if err != nil {
		return nil, "", "", err
	}
	body, _ := io.ReadAll(br)
	th := gtextproto.HeaderFromMap(map[string][]string(mh))

	var parts []mimePart
	if err := walkParts(th, bytes.NewReader(body), "", &parts); err != nil {
		return nil, "", "", err
	}
	for _, p := range parts {
		if p.section == section {
			media := p.media
			if idx := strings.Index(media, ";"); idx > 0 {
				media = media[:idx]
			}
			return p.body, media, p.filename, nil
		}
	}
	return nil, "", "", errNoPart
}

// helpers
func cAccount(s *Server, r *http.Request) (*Account, error) {
	acc := s.AccountFromRequest(r)
	if acc == nil {
		return nil, errNoAuth
	}
	return acc, nil
}

var (
	errNoAuth = &APIError{NotifAuthError, "auth required"}
	errNoPart = &APIError{NotifCantGetMessage, "part not found"}
)
