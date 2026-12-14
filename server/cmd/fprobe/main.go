// Probe: точный FETCH как smgo MessageList + печать ошибок Collect.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	cl, err := imapclient.DialInsecure("127.0.0.1:1143", &imapclient.Options{
		DebugWriter: os.Stderr,
	})
	if err != nil {
		log.Fatal(err)
	}
	if err := cl.Login(os.Args[1], os.Args[2]).Wait(); err != nil {
		log.Fatal(err)
	}
	if _, err := cl.Select("SENT", nil).Wait(); err != nil {
		log.Fatal(err)
	}
	crit := &imap.SearchCriteria{}
	crit.Not = []imap.SearchCriteria{{Flag: []imap.Flag{imap.FlagDeleted}}}
	sd, err := cl.UIDSearch(crit, nil).Wait()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("search: %v\n", sd.All)
	opts := &imap.FetchOptions{UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection: []*imap.FetchItemBodySection{{
			Specifier:    imap.PartSpecifierHeader,
			HeaderFields: []string{"Authentication-Results", "X-DKIM-Authentication-Results"},
		}}}
	cmd := cl.Fetch(sd.All, opts)
	for msg := cmd.Next(); msg != nil; msg = cmd.Next() {
		buf, err := msg.Collect()
		if err != nil {
			fmt.Printf("COLLECT ERR: %v\n", err)
			continue
		}
		if buf == nil {
			fmt.Println("buf nil")
			continue
		}
		fmt.Printf("uid=%d seq=%d size=%d flags=%v env=%v bs=%v bodySec=%d\n",
			buf.UID, buf.SeqNum, buf.RFC822Size, buf.Flags, buf.Envelope == nil,
			buf.BodyStructure != nil, len(buf.BodySection))
		if buf.Envelope != nil {
			fmt.Printf("  subj=%q date=%q\n", buf.Envelope.Subject, buf.Envelope.Date)
		}
	}
	if err := cmd.Close(); err != nil {
		fmt.Println("CLOSE ERR:", err)
	}
	cl.Logout().Wait()
}
