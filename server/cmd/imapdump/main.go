// imapdump: fetch one message raw by UID to stdout.
// usage: imapdump -user u -pass p -folder INBOX -uid 123 > msg.eml
package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"os"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	host := flag.String("host", "mail.example.com", "host")
	user := flag.String("user", "", "user")
	pass := flag.String("pass", "", "pass")
	folder := flag.String("folder", "INBOX", "folder")
	uid := flag.Int("uid", 0, "uid")
	flag.Parse()
	opts := &imapclient.Options{TLSConfig: &tls.Config{ServerName: *host}}
	c, err := imapclient.DialTLS(*host+":993", opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dial:", err)
		os.Exit(1)
	}
	defer c.Close()
	if err := c.Login(*user, *pass).Wait(); err != nil {
		fmt.Fprintln(os.Stderr, "login:", err)
		os.Exit(1)
	}
	if _, err := c.Select(*folder, nil).Wait(); err != nil {
		fmt.Fprintln(os.Stderr, "select:", err)
		os.Exit(1)
	}
	items := imap.UIDSetNum(imap.UID(*uid))
	fopts := &imap.FetchOptions{UID: true, BodySection: []*imap.FetchItemBodySection{{}}}
	cmd := c.Fetch(items, fopts)
	defer cmd.Close()
	for m := cmd.Next(); m != nil; m = cmd.Next() {
		buf, err := m.Collect()
		if err != nil {
			fmt.Fprintln(os.Stderr, "collect:", err)
			os.Exit(1)
		}
		for _, bs := range buf.BodySection {
			os.Stdout.Write(bs.Bytes)
		}
	}
}
