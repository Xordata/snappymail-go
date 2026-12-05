// Package smtpx sends messages over SMTP (STARTTLS/SSL + PLAIN/LOGIN auth).
package smtpx

import (
	"crypto/tls"
	"fmt"
	"net"

	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"

	"smgo/internal/config"
)

// Send delivers msg bytes from envelope sender `from` to rcpts via the
// domain SMTP conn block. user/pass are the SMTP credentials.
// globalVerify is the application.ini fallback; the domain JSON
// SMTP.ssl.verify_peer takes precedence (imapx.Dial parity — prod uses
// SMTP.host=localhost with verify_peer=false).
func Send(c config.Conn, from string, rcpts []string, msg []byte, user, pass string, globalVerify bool) error {
	addr := net.JoinHostPort(c.Host, fmt.Sprint(c.Port))
	verify := globalVerify
	if c.SSL.VerifyPeer != nil {
		verify = *c.SSL.VerifyPeer
	}
	tlsCfg := &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if !verify {
		tlsCfg.InsecureSkipVerify = true
	}

	var (
		cl  *smtp.Client
		err error
	)
	switch c.Type {
	case 1: // implicit TLS
		var conn *tls.Conn
		conn, err = tls.Dial("tcp", addr, tlsCfg)
		if err == nil {
			cl = smtp.NewClient(conn)
		}
	case 2: // STARTTLS
		cl, err = smtp.DialStartTLS(addr, tlsCfg)
	default: // plain
		var conn net.Conn
		conn, err = net.Dial("tcp", addr)
		if err == nil {
			cl = smtp.NewClient(conn)
		}
	}
	if err != nil {
		return err
	}
	defer cl.Close()

	if c.UseAuth == nil || *c.UseAuth {
		if ok, _ := cl.Extension("AUTH"); ok {
			err = cl.Auth(sasl.NewPlainClient("", user, pass))
			if err != nil {
				err = cl.Auth(sasl.NewLoginClient(user, pass))
			}
		}
		if err != nil {
			return err
		}
	}

	if err = cl.Mail(from, nil); err != nil {
		return err
	}
	for _, r := range rcpts {
		if err = cl.Rcpt(r, nil); err != nil {
			return err
		}
	}
	w, err := cl.Data()
	if err != nil {
		return err
	}
	if _, err = w.Write(msg); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	_ = cl.Quit()
	return nil
}
