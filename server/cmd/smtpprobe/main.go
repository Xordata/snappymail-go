// smtpx probe: send one message with explicit Conn params (verify override test)
package main

import (
	"flag"
	"fmt"
	"time"

	"smgo/internal/config"
	"smgo/internal/smtpx"
)

func main() {
	f := false
	host := flag.String("host", "mail.xor.world", "")
	verify := flag.Bool("verify", false, "global verify fallback")
	flag.Parse()
	conn := config.Conn{
		Host: *host, Port: 465, Type: 1,
		SSL: config.SSLBlock{VerifyPeer: &f},
	}
	msg := "From: test1@xor.world\r\nTo: test2@xor.world\r\nSubject: SMTPX-PEEK-FIX " + time.Now().Format("150405") + "\r\n\r\nbody\r\n"
	err := smtpx.Send(conn, "test1@xor.world", []string{"test2@xor.world"}, []byte(msg), "test1@xor.world", "1245612456", *verify)
	fmt.Println("send err:", err)
}
