package main

// searchprobe: verify maddy accepts go-imap v2 encoded SEARCH criteria.

import (
	"flag"
	"fmt"
	"log"
	"time"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	user := flag.String("user", "", "user")
	pass := flag.String("pass", "", "pass")
	flag.Parse()

	cl, err := imapclient.DialTLS("mail.example.com:993", nil)
	if err != nil {
		log.Fatal(err)
	}
	defer cl.Close()
	if err := cl.Login(*user, *pass).Wait(); err != nil {
		log.Fatal(err)
	}
	if _, err := cl.Select("INBOX", nil).Wait(); err != nil {
		log.Fatal(err)
	}

	try := func(name string, crit *imap.SearchCriteria, opts *imap.SearchOptions) {
		sd, err := cl.UIDSearch(crit, opts).Wait()
		if err != nil {
			fmt.Printf("%-28s ERR %v\n", name, err)
			return
		}
		fmt.Printf("%-28s OK count=%d all=%v\n", name, sd.Count, sd.All)
	}

	hdr := func(k, v string) imap.SearchCriteriaHeaderField {
		return imap.SearchCriteriaHeaderField{Key: k, Value: v}
	}
	// flat prefix OR OR FROM TO CC (PHP fast_simple_search form)
	or3 := imap.SearchCriteria{Or: [][2]imap.SearchCriteria{
		{{Header: []imap.SearchCriteriaHeaderField{hdr("From", "test")}},
			{Or: [][2]imap.SearchCriteria{
				{{Header: []imap.SearchCriteriaHeaderField{hdr("To", "test")}},
					{Header: []imap.SearchCriteriaHeaderField{hdr("Cc", "test")}}},
			}}},
	}}
	try("OR-nested plain", &or3, nil)
	try("OR-nested RETURN-ALL", &or3, &imap.SearchOptions{ReturnAll: true})

	try("UNDELETED", &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagDeleted}}, nil)
	try("SEEN", &imap.SearchCriteria{Flag: []imap.Flag{imap.FlagSeen}}, nil)
	try("UNSEEN", &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}, nil)
	try("nonascii SUBJECT", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{hdr("Subject", "тест")}}, nil)
	try("LARGER", &imap.SearchCriteria{Larger: 1000}, nil)
	try("SINCE", &imap.SearchCriteria{Since: parseDate("2026-01-01")}, nil)
	try("ON day", &imap.SearchCriteria{Since: parseDate("2026-11-17"), Before: parseDate("2026-11-18")}, nil)
	try("KEYWORD", &imap.SearchCriteria{Flag: []imap.Flag{"$label1"}}, nil)
	try("HEADER arbitrary", &imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{hdr("Content-Type", "application/")}}, nil)
	try("empty=ALL", &imap.SearchCriteria{}, nil)
}

func parseDate(s string) time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return t
}
