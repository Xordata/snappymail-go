package api

// Port of MailSo\Imap\SearchCriterias::fromString (PHP 3.0.1). Converts the
// SnappyMail search string — query form ("from=x&subject=y&unseen&attachment",
// built by the advanced-search popup) or token form ("from:x subject:y
// is:unseen,flagged") — into IMAP UID SEARCH criteria for go-imap.
//
// Capability gates mirror PHP: IN:subtree requires MULTISEARCH, OLDER/YOUNGER
// require WITHIN (maddy has neither → those branches are inert).
// fast_simple_search is true (MailSo Settings default, not overridden by
// RainLoop): free text becomes OR FROM/TO/CC/SUBJECT, not TEXT.

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	imap "github.com/emersion/go-imap/v2"
)

const searchRegExSrc = `in|e?mail|from|to|subject|has|is|date|since|before|text|body|size|larger|bigger|smaller|maxsize|minsize|keyword|older_than|newer_than|on|senton|sentsince|sentbefore|header`

var (
	reSearchPrefix = regexp.MustCompile(`(?i)^(` + searchRegExSrc + `):`)
	reToken        = regexp.MustCompile(`(?i)(` + searchRegExSrc + `):([^\s]*)`)
	reCompactColon = regexp.MustCompile(`(?i)(` + searchRegExSrc + `):\s+`)
	reDQ           = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	reSQ           = regexp.MustCompile(`'((?:[^'\\]|\\.)*)'`)
	reWS           = regexp.MustCompile(`\s+`)
)

type skv struct {
	name  string
	value string
	flag  bool
}

// skvMap: ordered set keyed by name; re-set keeps original position, new value
// (PHP array semantics).
type skvMap struct {
	order []string
	m     map[string]skv
}

func newSkvMap() *skvMap { return &skvMap{m: map[string]skv{}} }

func (s *skvMap) set(name, value string, flag bool) {
	if _, ok := s.m[name]; !ok {
		s.order = append(s.order, name)
	}
	s.m[name] = skv{name: name, value: value, flag: flag}
}

func (s *skvMap) del(name string) {
	if _, ok := s.m[name]; ok {
		delete(s.m, name)
		for i, n := range s.order {
			if n == name {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
	}
}

func normalizeSearchKey(k string) string {
	switch k {
	case "MAIL":
		return "EMAIL"
	case "TEXT":
		return "BODY"
	case "SIZE", "BIGGER", "MINSIZE":
		return "LARGER"
	case "MAXSIZE":
		return "SMALLER"
	}
	return k
}

var queryValueKeys = map[string]bool{"DATE": true, "BODY": true, "EMAIL": true, "FROM": true,
	"TO": true, "SUBJECT": true, "KEYWORD": true, "IN": true, "SMALLER": true, "LARGER": true,
	"SINCE": true, "ON": true, "SENTON": true, "SENTSINCE": true, "SENTBEFORE": true,
	"BEFORE": true, "OLDER": true, "YOUNGER": true, "HEADER": true}

var queryBoolKeys = map[string]bool{"ATTACHMENT": true, "FLAGGED": true, "UNFLAGGED": true,
	"SEEN": true, "UNSEEN": true, "ANSWERED": true, "UNANSWERED": true, "DELETED": true,
	"UNDELETED": true}

// parseQuerySearch — 'from=foo&to=test&unseen&attachment' (parse_str parity:
// array values joined with ',', last value wins).
func parseQuerySearch(s string) *skvMap {
	res := newSkvMap()
	if s == "" {
		return res
	}
	// PHP parity: $_GET preserves query-string order, and the EMAIL handler
	// unsets FROM/TO during the ordered foreach. url.Values is a Go map —
	// iterating it randomizes processing order (flaky EMAIL/FROM precedence),
	// so parse sequentially and group duplicates.
	order := make([]string, 0, 8)
	vals := make(map[string][]string)
	for _, pair := range strings.Split(s, "&") {
		if pair == "" {
			continue
		}
		k, v := pair, ""
		if i := strings.IndexByte(pair, '='); i >= 0 {
			k, v = pair[:i], pair[i+1:]
		}
		kd, err := url.QueryUnescape(k)
		if err != nil {
			continue
		}
		vd, err := url.QueryUnescape(v)
		if err != nil {
			vd = v
		}
		name := strings.ToUpper(kd)
		if _, seen := vals[name]; !seen {
			order = append(order, name)
		}
		vals[name] = append(vals[name], vd)
	}
	for _, name := range order {
		value := strings.Join(vals[name], ",")
		if name == "DATE" {
			value = strings.TrimRight(value, "/") + "/"
		}
		name = normalizeSearchKey(name)
		if queryValueKeys[name] {
			if value != "" {
				res.set(name, value, false)
			}
		} else if queryBoolKeys[name] {
			res.set(name, "", true)
		}
	}
	return res
}

func stripSpaces(s string) string {
	return strings.TrimSpace(reWS.ReplaceAllString(s, " "))
}

// stripcslashes-lite: unescape \X sequences (PHP stripcslashes for ASCII).
func unescQuotes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseTokenSearch — 'from:"foo" to:test is:unseen,flagged' (RainLoop form).
func parseTokenSearch(s string) *skvMap {
	res := newSkvMap()
	s = stripSpaces(s)
	s = reCompactColon.ReplaceAllString(s, "$1:")
	// quoted segments -> placeholder cache
	cache := map[string]string{}
	extract := func(re *regexp.Regexp, quote byte) {
		for _, m := range re.FindAllStringSubmatch(s, -1) {
			key := "\x00q" + strconv.Itoa(len(cache))
			cache[key] = string(quote) + unescQuotes(m[1]) + string(quote)
			s = strings.Replace(s, m[0], key, 1)
		}
	}
	extract(reDQ, '"')
	extract(reSQ, '\'')

	mm := reToken.FindAllStringSubmatch(s, -1)
	for _, m := range mm {
		s = strings.Replace(s, m[0], "", 1)
	}
	_ = stripSpaces(s) // PHP discards the remaining free text after tokens

	for _, m := range mm {
		name := strings.ToUpper(m[1])
		value := m[2]
		if value == "" {
			continue
		}
		name = normalizeSearchKey(name)
		switch {
		case name == "HAS" && regexp.MustCompile(`files?|attachments?`).MatchString(strings.ToLower(value)):
			res.set("ATTACHMENT", "", true)
		case name == "IS":
			for _, part := range strings.Split(strings.ToUpper(value), ",") {
				part = strings.TrimSpace(part)
				if part != "" {
					res.set(part, "", true)
				}
			}
		case name == "DATE":
			res.set(name, strings.ReplaceAll(value, ".", "-"), false)
		default:
			if v, ok := cache[value]; ok {
				value = strings.Trim(v, "\"' ")
			}
			res.set(name, value, false)
		}
	}
	return res
}

// reLooseDate — PHP DateTime::createFromFormat('Y-m-d', ...) parity: separators
// - / . : are interchangeable and trailing data is ignored (warning only).
var reLooseDate = regexp.MustCompile(`^(\d{4})\D(\d{1,2})\D(\d{1,2})`)

func parseSearchDate(s string) time.Time {
	m := reLooseDate.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}
	}
	y, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	d, _ := strconv.Atoi(m[3])
	if mo < 1 || mo > 12 || d < 1 || d > 31 {
		return time.Time{}
	}
	return time.Date(y, time.Month(mo), d, 0, 0, 0, 0, time.UTC)
}

// parseFriendlySize — PHP: strip non-[0-9KM], K=*1024, M=*1024*1024 (fallthrough).
func parseFriendlySize(s string) int64 {
	s = strings.ToUpper(s)
	var cleaned strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || c == 'K' || c == 'M' {
			cleaned.WriteByte(c)
		}
	}
	t := cleaned.String()
	last := byte(0)
	if t != "" {
		last = t[len(t)-1]
	}
	// PHP intval(): leading digit run only
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	n, _ := strconv.ParseInt(t[:i], 10, 64)
	switch last {
	case 'M':
		n *= 1024
		fallthrough
	case 'K':
		n *= 1024
	}
	return n
}

// parseISODurationP — minimal DateInterval("P...") subset: nY nM nW nD.
func parseISODurationP(v string) (years, months, days int, ok bool) {
	v = strings.ToUpper(strings.TrimSpace(v))
	if !strings.HasPrefix(v, "P") {
		return 0, 0, 0, false
	}
	v = v[1:]
	if i := strings.IndexByte(v, 'T'); i >= 0 {
		v = v[:i] // time part unsupported (PHP would add seconds; date-only parity)
	}
	num := ""
	seen := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= '0' && c <= '9' {
			num += string(c)
			continue
		}
		n, err := strconv.Atoi(num)
		num = ""
		if err != nil {
			return 0, 0, 0, false
		}
		seen = true
		switch c {
		case 'Y':
			years += n
		case 'M':
			months += n
		case 'W':
			days += n * 7
		case 'D':
			days += n
		default:
			return 0, 0, 0, false
		}
	}
	return years, months, days, seen && (years != 0 || months != 0 || days != 0)
}

func hdr(k, v string) imap.SearchCriteria {
	return imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: k, Value: v}}}
}

// orChain: OR(a, OR(b, OR(c, ...))) — right-nested; OR is associative so the
// result set matches PHP's left-nested flat prefix form.
func orChain(crits ...imap.SearchCriteria) imap.SearchCriteria {
	if len(crits) == 0 {
		return imap.SearchCriteria{}
	}
	if len(crits) == 1 {
		return crits[0]
	}
	return imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{crits[0], orChain(crits[1:]...)}}}
}

// modifiedUTF7Encode — RFC 2152 modified UTF-7 as PHP mb_convert_encoding
// UTF7-IMAP: &- for &, non-ASCII runs as base64 of UTF-16BE (no padding,
// '/' -> ',') wrapped in &...-.
func modifiedUTF7Encode(s string) string {
	if s == "" || isASCIIString(s) {
		return strings.ReplaceAll(s, "&", "&-")
	}
	var b strings.Builder
	var run []rune
	flush := func() {
		if len(run) == 0 {
			return
		}
		var raw []byte
		for _, r := range run {
			if r > 0xFFFF {
				r -= 0x10000
				raw = append(raw, byte(0xD8|(r>>18)), byte((r>>10)&0xFF))
				raw = append(raw, 0xDC, byte(r&0xFF))
			} else {
				raw = append(raw, byte(r>>8), byte(r))
			}
		}
		enc := base64.StdEncoding.EncodeToString(raw)
		enc = strings.TrimRight(enc, "=")
		enc = strings.ReplaceAll(enc, "/", ",")
		b.WriteString("&" + enc + "-")
		run = run[:0]
	}
	for _, r := range s {
		if r >= 0x20 && r < 0x7f {
			flush()
			if r == '&' {
				b.WriteString("&-")
			} else {
				b.WriteRune(r)
			}
		} else {
			run = append(run, r)
		}
	}
	flush()
	return b.String()
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// buildSearchCriteria — SearchCriterias::fromString parity. hideDeleted adds
// UNDELETED unless the query itself mentions DELETED/UNDELETED.
func buildSearchCriteria(raw string, hideDeleted bool, hasCap func(string) bool) *imap.SearchCriteria {
	crit := &imap.SearchCriteria{}
	raw = strings.TrimSpace(raw)
	timeFilter := time.Time{}
	maxTime := func(t time.Time) {
		if t.After(timeFilter) {
			timeFilter = t
		}
	}
	hasDel, hasUndel := false, false

	if raw != "" {
		var lines *skvMap
		if reSearchPrefix.MatchString(raw) {
			lines = parseTokenSearch(raw)
		} else {
			lines = parseQuerySearch(raw)
		}
		if len(lines.order) == 0 {
			// free text, fast_simple_search=true: "OR OR OR FROM v TO v CC v SUBJECT v"
			crit.Or = append(crit.Or, [2]imap.SearchCriteria{hdr("From", raw),
				orChain(hdr("To", raw), hdr("Cc", raw), hdr("Subject", raw))})
		} else {
			for _, name := range append([]string(nil), lines.order...) {
				kv, ok := lines.m[name]
				if !ok {
					continue // removed by EMAIL handling (PHP unset parity)
				}
				v := kv.value
				switch name {
				case "IN":
					// MULTISEARCH only (maddy lacks it) — inert, PHP parity
				case "EMAIL":
					crit.Or = append(crit.Or, [2]imap.SearchCriteria{hdr("From", v),
						orChain(hdr("To", v), hdr("Cc", v))})
					lines.del("FROM")
					lines.del("TO")
				case "FROM", "SUBJECT":
					crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: titleHeader(name), Value: v})
				case "BODY":
					crit.Body = append(crit.Body, v)
				case "KEYWORD":
					crit.Flag = append(crit.Flag, imap.Flag(modifiedUTF7Encode(v)))
				case "TO":
					crit.Or = append(crit.Or, [2]imap.SearchCriteria{hdr("To", v), hdr("Cc", v)})
				case "ATTACHMENT":
					crit.Or = append(crit.Or, [2]imap.SearchCriteria{
						hdr("Content-Type", "application/"),
						orChain(hdr("Content-Type", "multipart/m"),
							hdr("Content-Type", "multipart/signed"),
							hdr("Content-Type", "multipart/report"))})
				case "HEADER":
					f := v
					val := ""
					if i := strings.IndexByte(v, ' '); i >= 0 {
						f, val = v[:i], v[i+1:]
					}
					crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: f, Value: val})
				case "FLAGGED":
					crit.Flag = append(crit.Flag, imap.FlagFlagged)
				case "UNFLAGGED":
					crit.NotFlag = append(crit.NotFlag, imap.FlagFlagged)
				case "SEEN", "READ":
					crit.Flag = append(crit.Flag, imap.FlagSeen)
				case "UNSEEN", "UNREAD":
					crit.NotFlag = append(crit.NotFlag, imap.FlagSeen)
				case "ANSWERED":
					crit.Flag = append(crit.Flag, imap.FlagAnswered)
				case "UNANSWERED":
					crit.NotFlag = append(crit.NotFlag, imap.FlagAnswered)
				case "DELETED":
					crit.Flag = append(crit.Flag, imap.FlagDeleted)
					hasDel = true
				case "UNDELETED":
					crit.NotFlag = append(crit.NotFlag, imap.FlagDeleted)
					hasUndel = true
				case "LARGER":
					crit.Larger = parseFriendlySize(v)
				case "SMALLER":
					crit.Smaller = parseFriendlySize(v)
				case "SINCE":
					maxTime(parseSearchDate(v))
				case "ON":
					if d := parseSearchDate(v); !d.IsZero() {
						crit.Since, crit.Before = d, d.AddDate(0, 0, 1)
					}
				case "SENTON":
					if d := parseSearchDate(v); !d.IsZero() {
						crit.SentSince, crit.SentBefore = d, d.AddDate(0, 0, 1)
					}
				case "SENTSINCE":
					crit.SentSince = parseSearchDate(v)
				case "SENTBEFORE":
					crit.SentBefore = parseSearchDate(v)
				case "BEFORE":
					crit.Before = parseSearchDate(v)
				case "DATE":
					var from, to time.Time
					parts := strings.Split(v, "/")
					if len(parts) == 2 {
						if parts[0] != "" {
							from = parseSearchDate(parts[0])
						}
						if parts[1] != "" {
							to = parseSearchDate(parts[1]).AddDate(0, 0, 1)
						}
					} else if v != "" {
						from = parseSearchDate(v)
						to = from.AddDate(0, 0, 1)
					}
					if !from.IsZero() {
						maxTime(from)
					}
					if !to.IsZero() {
						crit.Before = to
					}
				case "OLDER", "YOUNGER":
					// RFC 5032 WITHIN — maddy lacks it, PHP skips
				case "OLDER_THAN":
					if y, mo, d, ok := parseISODurationP("P" + v); ok {
						crit.Before = time.Now().AddDate(-y, -mo, -d)
					}
				case "NEWER_THAN":
					if y, mo, d, ok := parseISODurationP("P" + v); ok {
						maxTime(time.Now().AddDate(-y, -mo, -d))
					}
				}
			}
		}
	}

	if !timeFilter.IsZero() {
		if crit.Since.Before(timeFilter) {
			crit.Since = timeFilter
		}
	}
	if hideDeleted && !hasDel && !hasUndel {
		crit.NotFlag = append(crit.NotFlag, imap.FlagDeleted)
	}
	return crit
}

func titleHeader(k string) string {
	switch k {
	case "FROM":
		return "From"
	case "SUBJECT":
		return "Subject"
	}
	return k
}
