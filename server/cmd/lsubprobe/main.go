// lsubprobe: check LIST SUBSCRIBED support on maddy
package main

import (
	"crypto/tls"
	"flag"
	"fmt"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	user := flag.String("user", "", "")
	pass := flag.String("pass", "", "")
	flag.Parse()
	opts := &imapclient.Options{TLSConfig: &tls.Config{ServerName: "mail.example.com"}}
	c, err := imapclient.DialTLS("mail.example.com:993", opts)
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer c.Close()
	if err := c.Login(*user, *pass).Wait(); err != nil {
		fmt.Println("login:", err)
		return
	}
	fmt.Println("caps:", c.Caps())

	// 1. LIST SUBSCRIBED "" "*"
	l, err := c.List("", "*", &imap.ListOptions{SelectSubscribed: true}).Collect()
	fmt.Println("== SelectSubscribed err:", err)
	for _, d := range l {
		fmt.Printf("  %q attrs=%v\n", d.Mailbox, d.Attrs)
	}

	// 2. plain LIST — do attrs include \Subscribed?
	l2, err2 := c.List("", "*", nil).Collect()
	fmt.Println("== plain err:", err2)
	for _, d := range l2 {
		fmt.Printf("  %q attrs=%v\n", d.Mailbox, d.Attrs)
	}
}
