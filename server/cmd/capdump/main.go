package main

// capdump: login to IMAP via imapx and print the raw capability list.

import (
	"flag"
	"fmt"
	"log"
	"sort"

	imap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

func main() {
	user := flag.String("user", "", "user")
	pass := flag.String("pass", "", "pass")
	host := flag.String("host", "mail.example.com:993", "host:port")
	flag.Parse()

	cl, err := imapclient.DialTLS(*host, nil)
	if err != nil {
		log.Fatal(err)
	}
	defer cl.Close()
	if caps, err := cl.Capability().Wait(); err == nil {
		dump("PRE-AUTH", caps)
	}
	if err := cl.Login(*user, *pass).Wait(); err != nil {
		log.Fatal(err)
	}
	caps, err := cl.Capability().Wait()
	if err != nil {
		log.Fatal(err)
	}
	dump("POST-AUTH", caps)
}

func dump(label string, cs imap.CapSet) {
	var out []string
	for c := range cs {
		out = append(out, string(c))
	}
	sort.Strings(out)
	fmt.Println(label+":", out)
}

