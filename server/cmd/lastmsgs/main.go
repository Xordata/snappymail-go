// lastmsgs: print last N messages of a folder (uid, flags, from, subject, date)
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
	n := flag.Int("n", 5, "")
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
	sd, err := c.Select(*folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		fmt.Println("select:", err)
		return
	}
	lo := imap.UID(1)
	if sd.UIDNext > imap.UID(*n) {
		lo = sd.UIDNext - imap.UID(*n)
	}
	cmd := c.Fetch(imap.UIDSet{{Start: lo}}, &imap.FetchOptions{UID: true, Flags: true, Envelope: true, RFC822Size: true})
	defer cmd.Close()
	for m := cmd.Next(); m != nil; m = cmd.Next() {
		b, err := m.Collect()
		if err != nil {
			fmt.Println("collect:", err)
			continue
		}
		env := b.Envelope
		fmt.Printf("uid=%d size=%d flags=%v from=%s subj=%s date=%v\n",
			b.UID, b.RFC822Size, b.Flags, env.From[0].Mailbox+"@"+env.From[0].Host, env.Subject, env.Date)
	}
}
