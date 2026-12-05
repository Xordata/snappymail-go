// fetchallprobe: replicate imapx.FetchAll's FETCH and print FLAGS per message
package main

import (
	"crypto/tls"
	"flag"
	"fmt"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	user := flag.String("user", "", "")
	pass := flag.String("pass", "", "")
	folder := flag.String("folder", "INBOX", "")
	mode := flag.String("mode", "peek", "peek|nopeek")
	flag.Parse()
	opts := &imapclient.Options{TLSConfig: &tls.Config{ServerName: "mail.xor.world"}}
	c, err := imapclient.DialTLS("mail.xor.world:993", opts)
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer c.Close()
	if err := c.Login(*user, *pass).Wait(); err != nil {
		fmt.Println("login:", err)
		return
	}
	if _, err := c.Select(*folder, nil).Wait(); err != nil {
		fmt.Println("select:", err)
		return
	}
	peek := *mode == "peek"
	fopts := &imap.FetchOptions{
		UID: true, Envelope: true, Flags: true, InternalDate: true, RFC822Size: true,
		BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
		BodySection: []*imap.FetchItemBodySection{{
			Specifier:    imap.PartSpecifierHeader,
			HeaderFields: []string{"Authentication-Results", "X-DKIM-Authentication-Results"},
			Peek:         peek,
		}},
	}
	sd, err := c.UIDSearch(new(imap.SearchCriteria), nil).Wait()
	if err != nil {
		fmt.Println("search:", err)
		return
	}
	cmd := c.Fetch(sd.All, fopts)
	defer cmd.Close()
	n := 0
	for m := cmd.Next(); m != nil; m = cmd.Next() {
		b, err := m.Collect()
		if err != nil {
			fmt.Println("collect:", err)
			continue
		}
		if b.UID > 70 {
			fmt.Println("UID", b.UID, "FLAGS", b.Flags)
			n++
		}
	}
	fmt.Println("done", n)
}
