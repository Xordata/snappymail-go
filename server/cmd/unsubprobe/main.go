package main

// one-off probe: dump raw headers of a message (delete after use)

import (
	"flag"
	"fmt"

	"smgo/internal/config"
	"smgo/internal/imapx"
)

func main() {
	host := flag.String("host", "mail.xor.world", "")
	user := flag.String("user", "", "")
	pass := flag.String("pass", "", "")
	uid := flag.Uint("uid", 0, "")
	flag.Parse()
	cl, err := imapx.Dial(config.Conn{Host: *host, Port: 993, Type: 1}, *user, *pass, true)
	if err != nil {
		panic(err)
	}
	defer cl.Close()
	buf, err := cl.FetchRaw("INBOX", uint32(*uid))
	if err != nil {
		panic(err)
	}
	for _, bs := range buf.BodySection {
		fmt.Printf("section len=%d\n", len(bs.Bytes))
		n := len(bs.Bytes)
		if n > 700 {
			n = 700
		}
		fmt.Printf("%s\n", bs.Bytes[:n])
	}
}
