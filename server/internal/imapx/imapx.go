// Package imapx wraps emersion/go-imap v2 for the operations SnappyMail needs.
package imapx

import (
	"crypto/tls"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"smgo/internal/config"
)

// Client is a logged-in IMAP connection.
type Client struct {
	C   *imapclient.Client
	cap imap.CapSet
}

// Dial connects and logs in according to the domain IMAP block.
func Dial(conn config.Conn, login, pass string, globalVerify bool) (*Client, error) {
	addr := net.JoinHostPort(conn.Host, fmt.Sprint(conn.Port))

	verify := globalVerify
	if conn.SSL.VerifyPeer != nil {
		verify = *conn.SSL.VerifyPeer
	}
	tlsCfg := &tls.Config{ServerName: conn.Host}
	if !verify {
		tlsCfg.InsecureSkipVerify = true
	}

	dialer := &net.Dialer{Timeout: 30 * time.Second}
	opts := &imapclient.Options{TLSConfig: tlsCfg, Dialer: dialer}

	var (
		c   *imapclient.Client
		err error
	)
	switch conn.Type {
	case 1:
		c, err = imapclient.DialTLS(addr, opts)
	case 2:
		c, err = imapclient.DialStartTLS(addr, opts)
	default:
		c, err = imapclient.DialInsecure(addr, opts)
	}
	if err != nil {
		return nil, fmt.Errorf("imap dial %s: %w", addr, err)
	}
	if err := c.Login(login, pass).Wait(); err != nil {
		c.Close()
		return nil, fmt.Errorf("imap login %s@%s: %w", login, addr, err)
	}
	cl := &Client{C: c}
	if caps, err2 := c.Capability().Wait(); err2 == nil {
		cl.cap = caps
	}
	return cl, nil
}

// Close logs out and closes.
func (cl *Client) Close() {
	_ = cl.C.Logout().Wait()
	_ = cl.C.Close()
}

// HasCap reports an IMAP capability (case-insensitive).
func (cl *Client) HasCap(name string) bool {
	_, ok := cl.cap[imap.Cap(strings.ToUpper(name))]
	return ok
}

// Capabilities returns the raw capability list minus IMAP4*/AUTH*/SASL*/LOGINDISABLED.
func (cl *Client) Capabilities() []string {
	var res []string
	for c := range cl.cap {
		s := string(c)
		u := strings.ToUpper(s)
		if strings.HasPrefix(u, "IMAP") || strings.HasPrefix(u, "AUTH") ||
			strings.HasPrefix(u, "SASL") || u == "LOGINDISABLED" {
			continue
		}
		res = append(res, s)
	}
	if res == nil {
		res = []string{}
	}
	return res
}

// Folder is a normalized LIST result.
type Folder struct {
	Name        string
	FullName    string
	Delimiter   string
	Attributes  []string
	Subscribed  bool
	NoSelect    bool
	HasChildren bool
	Total       *uint32
	Unread      *uint32
	UIDNext     uint32
	UIDValidity uint32
	Role        string
	special     map[string]bool
}

// List returns all folders with statuses.
func (cl *Client) List() ([]*Folder, error) {
	// PHP parity: RETURN options only when the server advertises them
	// (maddy has neither LIST-EXTENDED nor LIST-STATUS and tolerates them silently).
	opts := &imap.ListOptions{}
	if cl.HasCap("LIST-EXTENDED") {
		opts.ReturnSubscribed = true
	}
	if cl.HasCap("LIST-STATUS") {
		opts.ReturnStatus = &imap.StatusOptions{
			NumMessages: true,
			NumUnseen:   true,
			UIDNext:     true,
			UIDValidity: true,
		}
	}
	if cl.HasCap("SPECIAL-USE") {
		opts.ReturnSpecialUse = true
	}
	list, err := cl.C.List("", "*", opts).Collect()
	if err != nil {
		return nil, err
	}
	res := make([]*Folder, 0, len(list))
	for _, ld := range list {
		if ld.Mailbox == "" {
			continue
		}
		f := &Folder{FullName: ld.Mailbox, Delimiter: string(ld.Delim), special: map[string]bool{}}
		if f.Delimiter != "" {
			f.Name = ld.Mailbox[lastIndex(ld.Mailbox, []rune(f.Delimiter)[0])+1:]
		} else {
			f.Name = ld.Mailbox
		}
		for _, a := range ld.Attrs {
			// PHP MailSo Folder::setAttributes lowercases everything;
			// frontend checks attr('\noselect'), attr('\subscribed') etc. lowercase
			s := strings.ToLower(string(a))
			f.Attributes = append(f.Attributes, s)
			switch strings.ToUpper(s) {
			case `\SUBSCRIBED`:
				f.Subscribed = true
			case `\NOSELECT`:
				f.NoSelect = true
			case `\HASCHILDREN`:
				f.HasChildren = true
			case `\SENT`:
				f.special["sent"] = true
			case `\DRAFTS`:
				f.special["drafts"] = true
			case `\JUNK`:
				f.special["junk"] = true
			case `\TRASH`:
				f.special["trash"] = true
			case `\ARCHIVE`:
				f.special["archive"] = true
			case `\INBOX`:
				f.special["inbox"] = true
			case `\ALL`:
				f.special["all"] = true
			case `\FLAGGED`:
				f.special["flagged"] = true
			case `\IMPORTANT`:
				f.special["important"] = true
			}
		}
		// PHP MailSo Folder::Role(): priority order, then INBOX fallback
		for _, r := range []string{"inbox", "all", "archive", "drafts", "flagged", "important", "junk", "sent", "trash"} {
			if f.special[r] {
				f.Role = r
				break
			}
		}
		if f.Role == "" && strings.EqualFold(f.FullName, "INBOX") {
			f.Role = "inbox"
		}
		if ld.ChildInfo != nil && ld.ChildInfo.Subscribed {
			f.Subscribed = true
		}
		if ld.Status != nil {
			f.Total = ld.Status.NumMessages
			f.Unread = ld.Status.NumUnseen
			f.UIDNext = uint32(ld.Status.UIDNext)
			f.UIDValidity = ld.Status.UIDValidity
		}
		res = append(res, f)
	}
	// servers without LIST-STATUS (e.g. maddy): per-folder STATUS
	for _, f := range res {
		if f.Total == nil {
			if st, err := cl.Status(f.FullName); err == nil {
				t, u := st.Total, st.Unseen
				f.Total, f.Unread = &t, &u
				f.UIDNext, f.UIDValidity = st.UIDNext, st.UIDValidity
			}
		}
	}
	return res, nil
}

// StatusData is a folder STATUS summary.
type StatusData struct {
	Unseen      uint32
	Total       uint32
	UIDNext     uint32
	UIDValidity uint32
}

// Status fetches folder status.
func (cl *Client) Status(folder string) (*StatusData, error) {
	st, err := cl.C.Status(folder, &imap.StatusOptions{
		NumMessages: true, NumUnseen: true, UIDNext: true, UIDValidity: true,
	}).Wait()
	if err != nil {
		return nil, err
	}
	sd := &StatusData{UIDNext: uint32(st.UIDNext), UIDValidity: st.UIDValidity}
	if st.NumMessages != nil {
		sd.Total = *st.NumMessages
	}
	if st.NumUnseen != nil {
		sd.Unseen = *st.NumUnseen
	}
	return sd, nil
}

// Select selects a folder and returns its status.
func (cl *Client) Select(folder string) (*imap.SelectData, error) {
	return cl.C.Select(folder, nil).Wait()
}

// FetchAll fetches envelope-level data for all (optionally not-deleted) messages.
func (cl *Client) FetchAll(folder string, hideDeleted bool) ([]*imapclient.FetchMessageBuffer, *imap.SelectData, error) {
	return cl.FetchAllSearch(folder, hideDeleted, nil)
}

// FetchAllSearch is FetchAll restricted to messages matching extra search
// criteria (server-side UID SEARCH, PHP MailSo MessageList parity).
func (cl *Client) FetchAllSearch(folder string, hideDeleted bool, extra *imap.SearchCriteria) ([]*imapclient.FetchMessageBuffer, *imap.SelectData, error) {
	sel, err := cl.Select(folder)
	if err != nil {
		return nil, nil, err
	}
	crit := &imap.SearchCriteria{}
	if hideDeleted {
		crit.Not = []imap.SearchCriteria{{Flag: []imap.Flag{imap.FlagDeleted}}}
	}
	if extra != nil {
		crit.And(extra)
	}
	sd, err := cl.C.UIDSearch(crit, &imap.SearchOptions{ReturnAll: true}).Wait()
	if err != nil {
		// servers without ESEARCH (e.g. maddy): plain SEARCH
		sd, err = cl.C.UIDSearch(crit, nil).Wait()
	}
	if err != nil {
		return nil, nil, err
	}
	if us, ok := sd.All.(imap.UIDSet); ok && len(us) == 0 {
		return []*imapclient.FetchMessageBuffer{}, sel, nil
	}
	opts := &imap.FetchOptions{UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection: []*imap.FetchItemBodySection{{
			Specifier:    imap.PartSpecifierHeader,
			HeaderFields: []string{"Authentication-Results", "X-DKIM-Authentication-Results"},
			// MUST be PEEK: a non-PEEK body fetch makes the server report the
			// implicitly-set \Seen in this very response (maddy does), so every
			// message would look read in the list and the SPA would never send
			// MessageSetSeen. PHP MailSo fetches with BODY.PEEK as well.
			Peek: true,
		}}}
	cmd := cl.C.Fetch(sd.All, opts)
	defer cmd.Close()
	var res []*imapclient.FetchMessageBuffer
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		buf, err := msg.Collect()
		if err != nil {
			continue
		}
		res = append(res, buf)
	}
	return res, sel, nil
}

// FetchRaw fetches the full RFC822 source of one message plus meta.
func (cl *Client) FetchRaw(folder string, uid uint32) (*imapclient.FetchMessageBuffer, error) {
	if _, err := cl.Select(folder); err != nil {
		return nil, err
	}
	opts := &imap.FetchOptions{
		UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		// PEEK for PHP parity (MailSo reads via BODY.PEEK): \Seen must only be
		// set explicitly (frontend MessageSetSeen / read_auto), never as a side
		// effect of viewing or downloading the raw message.
		BodySection: []*imap.FetchItemBodySection{{Peek: true}},
	}
	cmd := cl.C.Fetch(imap.UIDSetNum(imap.UID(uid)), opts)
	defer cmd.Close()
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		buf, err := msg.Collect()
		if err != nil {
			return nil, err
		}
		return buf, nil
	}
	return nil, fmt.Errorf("message %d not found in %s", uid, folder)
}

// ParseSection converts "1.2" to []int{1,2}; "" -> nil.
func ParseSection(section string) []int {
	if section == "" {
		return nil
	}
	var res []int
	for _, p := range strings.Split(section, ".") {
		n, err := atoiLocal(p)
		if err != nil {
			return nil
		}
		res = append(res, n)
	}
	return res
}

func atoiLocal(s string) (int, error) {
	n := 0
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("bad number")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}

// FetchPart fetches one MIME part body (section "" = whole message).
func (cl *Client) FetchPart(folder string, uid uint32, section string) ([]byte, error) {
	return cl.fetchSection(folder, uid, section, imap.PartSpecifierNone)
}

// FetchPeekPart fetches BODY.PEEK[section] without touching the \Seen flag.
// When mime is true the section's MIME headers are fetched (section.MIME).
func (cl *Client) FetchPeekPart(folder string, uid uint32, section string, mime bool) ([]byte, error) {
	spec := imap.PartSpecifierNone
	if mime {
		spec = imap.PartSpecifierMIME
	}
	return cl.fetchSection(folder, uid, section, spec)
}

func (cl *Client) fetchSection(folder string, uid uint32, section string, spec imap.PartSpecifier) ([]byte, error) {
	if _, err := cl.Select(folder); err != nil {
		return nil, err
	}
	opts := &imap.FetchOptions{
		BodySection: []*imap.FetchItemBodySection{{Specifier: spec, Part: ParseSection(section), Peek: true}},
	}
	cmd := cl.C.Fetch(imap.UIDSetNum(imap.UID(uid)), opts)
	defer cmd.Close()
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		buf, err := msg.Collect()
		if err != nil {
			return nil, err
		}
		if len(buf.BodySection) == 0 {
			return nil, fmt.Errorf("part %q not found", section)
		}
		return buf.BodySection[0].Bytes, nil
	}
	return nil, fmt.Errorf("message %d not found", uid)
}

// StoreFlags applies flag operations to UIDs.
func (cl *Client) StoreFlags(folder string, uids []uint32, add, del []string) error {
	if _, err := cl.Select(folder); err != nil {
		return err
	}
	set := uidSet(uids)
	if len(add) > 0 {
		st := imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: flags(add)}
		if err := cl.C.Store(set, &st, &imap.StoreOptions{}).Close(); err != nil {
			return err
		}
	}
	if len(del) > 0 {
		st := imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: flags(del)}
		if err := cl.C.Store(set, &st, &imap.StoreOptions{}).Close(); err != nil {
			return err
		}
	}
	return nil
}

// StoreFlagsSeq stores flags for a raw UID sequence string (e.g. "1:*" or "3,7,11"),
// mirroring PHP MailClient::MessageSetFlag with a SequenceSet built from a string.
func (cl *Client) StoreFlagsSeq(folder, seq string, add, del []string) error {
	if _, err := cl.Select(folder); err != nil {
		return err
	}
	set, err := parseUIDSetStr(seq)
	if err != nil {
		return err
	}
	if len(add) > 0 {
		st := imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: flags(add)}
		if err := cl.C.Store(set, &st, &imap.StoreOptions{}).Close(); err != nil {
			return err
		}
	}
	if len(del) > 0 {
		st := imap.StoreFlags{Op: imap.StoreFlagsDel, Silent: true, Flags: flags(del)}
		if err := cl.C.Store(set, &st, &imap.StoreOptions{}).Close(); err != nil {
			return err
		}
	}
	return nil
}

// Delete marks deleted and expunges; returns new uidnext.
func (cl *Client) Delete(folder string, uids []uint32) (uint32, error) {
	if err := cl.StoreFlags(folder, uids, []string{"\\Deleted"}, nil); err != nil {
		return 0, err
	}
	if err := cl.C.UIDExpunge(uidSet(uids)).Close(); err != nil {
		_ = cl.C.Expunge().Close()
	}
	sel, err := cl.Select(folder)
	if err != nil {
		return 0, nil
	}
	return uint32(sel.UIDNext), nil
}

// Move moves uids to dest (MOVE or COPY+DELETE); returns new uidnext of source.
func (cl *Client) Move(from, to string, uids []uint32) (uint32, error) {
	if _, err := cl.Select(from); err != nil {
		return 0, err
	}
	set := uidSet(uids)
	if _, err := cl.C.Move(set, to).Wait(); err != nil {
		if _, err := cl.C.Copy(set, to).Wait(); err != nil {
			return 0, err
		}
		if err := cl.StoreFlags(from, uids, []string{"\\Deleted"}, nil); err != nil {
			return 0, err
		}
		_ = cl.C.UIDExpunge(set).Close()
	}
	sel, err := cl.Select(from)
	if err != nil {
		return 0, nil
	}
	return uint32(sel.UIDNext), nil
}

// Copy copies uids to dest.
func (cl *Client) Copy(from, to string, uids []uint32) error {
	if _, err := cl.Select(from); err != nil {
		return err
	}
	_, err := cl.C.Copy(uidSet(uids), to).Wait()
	return err
}

// QuotaRoot returns used/limit in KB (0,0,nil if unsupported).
func (cl *Client) QuotaRoot(folder string) (used, quota int64, err error) {
	qd, err := cl.C.GetQuotaRoot(folder).Wait()
	if err != nil || len(qd) == 0 {
		return 0, 0, err
	}
	res, ok := qd[0].Resources[imap.QuotaResourceStorage]
	if !ok {
		return 0, 0, nil
	}
	return res.Usage, res.Limit, nil
}

// CreateFolder creates a folder and subscribes.
func (cl *Client) CreateFolder(name string, subscribe bool) error {
	if err := cl.C.Create(name, nil).Wait(); err != nil {
		return err
	}
	if subscribe {
		_ = cl.C.Subscribe(name).Wait()
	}
	return nil
}

// DeleteFolder removes a folder.
func (cl *Client) DeleteFolder(name string) error {
	return cl.C.Delete(name).Wait()
}

// RenameFolder renames a folder.
func (cl *Client) RenameFolder(old, newName string) error {
	return cl.C.Rename(old, newName, nil).Wait()
}

// Subscribe toggles subscription.
func (cl *Client) Subscribe(name string, on bool) error {
	if on {
		return cl.C.Subscribe(name).Wait()
	}
	return cl.C.Unsubscribe(name).Wait()
}

// Clear empties a folder.
func (cl *Client) Clear(folder string) error {
	if _, err := cl.Select(folder); err != nil {
		return err
	}
	sd, err := cl.C.UIDSearch(&imap.SearchCriteria{}, &imap.SearchOptions{ReturnAll: true}).Wait()
	if err != nil {
		sd, err = cl.C.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
	}
	if err != nil {
		return err
	}
	st := imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}
	if err := cl.C.Store(sd.All, &st, &imap.StoreOptions{}).Close(); err != nil {
		return err
	}
	return cl.C.Expunge().Close()
}

// Append adds a raw message to a folder, returns the appended UID (0 if the
// server did not report APPENDUID).
func (cl *Client) Append(folder string, msg []byte, fl []string) (uint32, error) {
	cmd := cl.C.Append(folder, int64(len(msg)), &imap.AppendOptions{Flags: flags(fl)})
	if _, err := cmd.Write(msg); err != nil {
		return 0, err
	}
	if err := cmd.Close(); err != nil {
		return 0, err
	}
	data, err := cmd.Wait()
	if err != nil {
		return 0, err
	}
	var uid uint32
	if data != nil {
		uid = uint32(data.UID)
	}
	return uid, nil
}

func uidSet(uids []uint32) imap.UIDSet {
	var set imap.UIDSet
	for _, u := range uids {
		set.AddNum(imap.UID(u))
	}
	return set
}

// parseUIDSetStr parses "3", "3,7", "1:*" style UID sequences
// (PHP MailSo SequenceSet from string). In go-imap v2 the value 0 encodes "*".
func parseUIDSetStr(s string) (imap.UIDSet, error) {
	var set imap.UIDSet
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if i := strings.Index(part, ":"); i >= 0 {
			start, err1 := strconv.ParseUint(strings.TrimSpace(part[:i]), 10, 32)
			stopStr := strings.TrimSpace(part[i+1:])
			if err1 != nil || start == 0 {
				return set, fmt.Errorf("bad UID range %q", part)
			}
			if stopStr == "*" {
				set.AddRange(imap.UID(start), 0)
				continue
			}
			stop, err2 := strconv.ParseUint(stopStr, 10, 32)
			if err2 != nil || stop == 0 {
				return set, fmt.Errorf("bad UID range %q", part)
			}
			set.AddRange(imap.UID(start), imap.UID(stop))
			continue
		}
		if part == "*" {
			set.AddNum(0)
			continue
		}
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil || n == 0 {
			return set, fmt.Errorf("bad UID %q", part)
		}
		set.AddNum(imap.UID(n))
	}
	return set, nil
}

func flags(ss []string) []imap.Flag {
	res := make([]imap.Flag, 0, len(ss))
	for _, s := range ss {
		res = append(res, imap.Flag(s))
	}
	return res
}

func lastIndex(s string, r rune) int {
	last := -1
	for i, c := range s {
		if c == r {
			last = i
		}
	}
	return last
}
