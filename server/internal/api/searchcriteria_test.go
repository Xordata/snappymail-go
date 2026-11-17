package api

import (
	"testing"
	"time"

	imap "github.com/emersion/go-imap/v2"
)

func noCap(string) bool { return false }

func hasHdr(c *imap.SearchCriteria, key, val string) bool {
	for _, h := range c.Header {
		if h.Key == key && h.Value == val {
			return true
		}
	}
	return false
}

func hasNotFlag(c *imap.SearchCriteria, f imap.Flag) bool {
	for _, x := range c.NotFlag {
		if x == f {
			return true
		}
	}
	return false
}

func hasFlag(c *imap.SearchCriteria, f imap.Flag) bool {
	for _, x := range c.Flag {
		if x == f {
			return true
		}
	}
	return false
}

func TestSearchFreeText(t *testing.T) {
	c := buildSearchCriteria("hello world", true, noCap)
	if len(c.Or) != 1 {
		t.Fatalf("want 1 Or, got %d: %+v", len(c.Or), c.Or)
	}
	if c.Or[0][0].Header[0].Key != "From" || c.Or[0][0].Header[0].Value != "hello world" {
		t.Errorf("first Or arm not FROM: %+v", c.Or[0][0])
	}
	// nested: OR(TO, OR(CC, SUBJECT))
	n := c.Or[0][1]
	if n.Or[0][0].Header[0].Key != "To" || n.Or[0][1].Or[0][0].Header[0].Key != "Cc" ||
		n.Or[0][1].Or[0][1].Header[0].Key != "Subject" {
		t.Errorf("bad nested OR: %+v", n)
	}
	if !hasNotFlag(c, imap.FlagDeleted) {
		t.Error("UNDELETED missing")
	}
}

func TestSearchQueryString(t *testing.T) {
	c := buildSearchCriteria("from=alice&subject=hi&unseen", true, noCap)
	if !hasHdr(c, "From", "alice") || !hasHdr(c, "Subject", "hi") {
		t.Errorf("headers: %+v", c.Header)
	}
	if !hasNotFlag(c, imap.FlagSeen) || !hasNotFlag(c, imap.FlagDeleted) {
		t.Errorf("flags: %+v %+v", c.Flag, c.NotFlag)
	}
	c = buildSearchCriteria("email=x@y.z&from=ignored&to=ignored", true, noCap)
	if len(c.Header) != 0 {
		t.Errorf("FROM/TO must be dropped by EMAIL: %+v", c.Header)
	}
	if c.Or[0][0].Header[0].Key != "From" || c.Or[0][1].Or[0][0].Header[0].Key != "To" ||
		c.Or[0][1].Or[0][1].Header[0].Key != "Cc" {
		t.Errorf("EMAIL OR chain: %+v", c.Or)
	}
	c = buildSearchCriteria("text=hello", true, noCap)
	if len(c.Body) != 1 || c.Body[0] != "hello" {
		t.Errorf("TEXT->BODY: %+v", c.Body)
	}
	c = buildSearchCriteria("size=10K", true, noCap)
	if c.Larger != 10240 {
		t.Errorf("size: %d", c.Larger)
	}
	c = buildSearchCriteria("attachment&flagged", true, noCap)
	if len(c.Or) != 1 || c.Or[0][0].Header[0].Key != "Content-Type" {
		t.Errorf("attachment: %+v", c.Or)
	}
	if !hasFlag(c, imap.FlagFlagged) {
		t.Error("flagged missing")
	}
}

func TestSearchTokenString(t *testing.T) {
	c := buildSearchCriteria("from:\"Doe, John\" to:bob is:unseen,flagged", true, noCap)
	if !hasHdr(c, "From", "Doe, John") {
		t.Errorf("quoted from: %+v", c.Header)
	}
	if len(c.Or) != 1 || c.Or[0][0].Header[0].Key != "To" || c.Or[0][1].Header[0].Key != "Cc" {
		t.Errorf("to: OR TO/CC expected: %+v %+v", c.Header, c.Or)
	}
	if !hasNotFlag(c, imap.FlagSeen) || !hasFlag(c, imap.FlagFlagged) {
		t.Errorf("is: flags %+v %+v", c.Flag, c.NotFlag)
	}
	// free text after tokens is discarded (PHP parity)
	c = buildSearchCriteria("from:foo leftover", true, noCap)
	if len(c.Or) != 0 || !hasHdr(c, "From", "foo") {
		t.Errorf("leftover must be dropped: %+v %+v", c.Header, c.Or)
	}
	c = buildSearchCriteria("has:attachment", true, noCap)
	if len(c.Or) != 1 {
		t.Errorf("has:attachment: %+v", c.Or)
	}
}

func TestSearchDates(t *testing.T) {
	c := buildSearchCriteria("since=2026-11-01", true, noCap)
	want := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if !c.Since.Equal(want) {
		t.Errorf("since: %v", c.Since)
	}
	// PHP quirk: query-form DATE gets a trailing '/' appended -> explode gives
	// 3 parts -> treated as a single date (SINCE d, BEFORE d+1).
	c = buildSearchCriteria("date=2026-11-01/2026-11-10", true, noCap)
	if !c.Since.Equal(want) {
		t.Errorf("date since: %v", c.Since)
	}
	if !c.Before.Equal(time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("date before (query quirk): %v", c.Before)
	}
	// token form keeps the range
	c = buildSearchCriteria("date:2026-11-01/2026-11-10", true, noCap)
	if !c.Since.Equal(want) || !c.Before.Equal(time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("token date range: %v %v", c.Since, c.Before)
	}
	c = buildSearchCriteria("on=2026.11.05", true, noCap) // token form: dots->dashes
	if c.Since.Day() != 5 || c.Before.Day() != 6 {
		t.Errorf("on: %v %v", c.Since, c.Before)
	}
}

func TestSearchCapabilityGates(t *testing.T) {
	// IN: needs MULTISEARCH, older_than falls back to BEFORE without WITHIN
	c := buildSearchCriteria("in=subtree&subject=x", true, noCap)
	if !hasHdr(c, "Subject", "x") || len(c.Or) != 0 {
		t.Errorf("IN must be inert without MULTISEARCH: %+v", c)
	}
	// older_than exists only in token form (PHP query whitelist lacks it)
	c = buildSearchCriteria("older_than:30D", true, noCap)
	if c.Before.IsZero() {
		t.Errorf("older_than should set BEFORE without WITHIN: %+v", c)
	}
	c = buildSearchCriteria("older_than=30D", true, noCap)
	if !c.Before.IsZero() || len(c.Header) != 0 || len(c.Or) != 1 {
		t.Errorf("query older_than must be dropped by whitelist (free text fallback): %+v", c)
	}
	c = buildSearchCriteria("subject=x", false, noCap)
	if hasNotFlag(c, imap.FlagDeleted) {
		t.Error("hideDeleted=false must not add UNDELETED")
	}
	c = buildSearchCriteria("is:deleted", true, noCap)
	if !hasFlag(c, imap.FlagDeleted) || hasNotFlag(c, imap.FlagDeleted) {
		t.Errorf("explicit DELETED suppresses UNDELETED: %+v %+v", c.Flag, c.NotFlag)
	}
}

func TestModifiedUTF7(t *testing.T) {
	cases := map[string]string{
		"plain":   "plain",
		"a&b":     "a&-b",
		"Важное":  "&BBIEMAQ2BD0EPgQ1-",
		"$label1": "$label1",
	}
	for in, want := range cases {
		if got := modifiedUTF7Encode(in); got != want {
			t.Errorf("modifiedUTF7(%q) = %q, want %q", in, got, want)
		}
	}
	c := buildSearchCriteria("keyword=Важное", true, noCap)
	if !hasFlag(c, imap.Flag("&BBIEMAQ2BD0EPgQ1-")) {
		t.Errorf("keyword flag: %+v", c.Flag)
	}
}
