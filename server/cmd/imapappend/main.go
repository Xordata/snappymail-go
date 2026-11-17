// imapappend: append a raw RFC822 file to an IMAP mailbox.
// usage: imapappend -host mail.example.com -user u -pass p -folder INBOX -file msg.eml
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
	file := flag.String("file", "", "message file")
	flag.Parse()
	b, err := os.ReadFile(*file)
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	opts := &imapclient.Options{TLSConfig: &tls.Config{ServerName: *host}}
	c, err := imapclient.DialTLS(*host+":993", opts)
	if err != nil {
		fmt.Println("dial:", err)
		os.Exit(1)
	}
	defer c.Close()
	if err := c.Login(*user, *pass).Wait(); err != nil {
		fmt.Println("login:", err)
		os.Exit(1)
	}
	cmd := c.Append(*folder, int64(len(b)), &imap.AppendOptions{Flags: []imap.Flag{imap.FlagSeen}})
	if _, err := cmd.Write(b); err != nil {
		fmt.Println("write:", err)
		os.Exit(1)
	}
	if err := cmd.Close(); err != nil {
		fmt.Println("close:", err)
		os.Exit(1)
	}
	if _, err := cmd.Wait(); err != nil {
		fmt.Println("append:", err)
		os.Exit(1)
	}
	fmt.Println("APPENDED", len(b))
}
