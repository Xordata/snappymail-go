// append an UNREAD (no \Seen) message. usage: appendunread -user u -pass p -file msg.eml
package main

import (
	"crypto/tls"
	"flag"
	"fmt"
	"os"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	user := flag.String("user", "", "")
	pass := flag.String("pass", "", "")
	folder := flag.String("folder", "INBOX", "")
	file := flag.String("file", "", "")
	flag.Parse()
	b, err := os.ReadFile(*file)
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	opts := &imapclient.Options{TLSConfig: &tls.Config{ServerName: "mail.xor.world"}}
	c, err := imapclient.DialTLS("mail.xor.world:993", opts)
	if err != nil {
		fmt.Println("dial:", err)
		os.Exit(1)
	}
	defer c.Close()
	if err := c.Login(*user, *pass).Wait(); err != nil {
		fmt.Println("login:", err)
		os.Exit(1)
	}
	cmd := c.Append(*folder, int64(len(b)), &imap.AppendOptions{})
	if _, err := cmd.Write(b); err != nil {
		fmt.Println("write:", err)
		os.Exit(1)
	}
	if err := cmd.Close(); err != nil {
		fmt.Println("close:", err)
		os.Exit(1)
	}
	if _, err := cmd.Wait(); err != nil {
		fmt.Println("wait:", err)
		os.Exit(1)
	}
	fmt.Println("APPENDED_UNREAD")
}
