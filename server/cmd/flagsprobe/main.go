// flagsprobe: print FLAGS for a uid (FLAGS-only fetch, no side effects)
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
	uid := flag.Int("uid", 0, "")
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
	if _, err := c.Select(*folder, &imap.SelectOptions{ReadOnly: true}).Wait(); err != nil {
		fmt.Println("select:", err)
		return
	}
	cmd := c.Fetch(imap.UIDSetNum(imap.UID(*uid)), &imap.FetchOptions{UID: true, Flags: true})
	defer cmd.Close()
	for m := cmd.Next(); m != nil; m = cmd.Next() {
		b, err := m.Collect()
		if err != nil {
			fmt.Println("collect:", err)
			continue
		}
		fmt.Println("UID", b.UID, "FLAGS", b.Flags)
	}
}
