package api

// Admin domain actions (RainLoop\Actions\AdminDomains parity) + autoconfig.

import (
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	gosmtp "github.com/emersion/go-smtp"
	"github.com/emersion/go-sasl"

	"smgo/internal/config"
)

func (s *Server) registerAdminDomainActions() {
	s.Register("AdminDomainList", s.DoAdminDomainList)
	s.Register("AdminDomainLoad", s.DoAdminDomainLoad)
	s.Register("AdminDomainSave", s.DoAdminDomainSave)
	s.Register("AdminDomainDelete", s.DoAdminDomainDelete)
	s.Register("AdminDomainDisable", s.DoAdminDomainDisable)
	s.Register("AdminDomainAliasSave", s.DoAdminDomainAliasSave)
	s.Register("AdminDomainMatch", s.DoAdminDomainMatch)
	s.Register("AdminDomainAutoconfig", s.DoAdminDomainAutoconfig)
	s.Register("AdminDomainTest", s.DoAdminDomainTest)
}

func (s *Server) DoAdminDomainList(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	includeAliases := true
	if v, ok := c.P["includeAliases"]; ok {
		includeAliases = paramBool(map[string]any{"v": v}, "v")
	}
	return s.Domains.AdminList(includeAliases), nil
}

func (s *Server) DoAdminDomainLoad(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	name := c.paramStr("name")
	if name == "" {
		return false, nil
	}
	raw, ok := s.Domains.RawLoad(name)
	if !ok {
		return false, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, nil
	}
	m["name"] = strings.ToLower(name)
	return m, nil
}

// connFromParam converts an action param map to config.Conn.
func connFromParam(v any) config.Conn {
	var conn config.Conn
	if v == nil {
		return conn
	}
	b, err := json.Marshal(v)
	if err != nil {
		return conn
	}
	_ = json.Unmarshal(b, &conn)
	return conn
}

// DoAdminDomainSave builds a domain from form params and writes the JSON file.
func (s *Server) DoAdminDomainSave(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	name := strings.ToLower(strings.TrimSpace(c.paramStr("name")))
	if name == "" {
		return false, nil
	}
	if paramBool(c.P, "create") && s.Domains.Get(name) != nil {
		return nil, &APIError{notifDomainExists, "Domain already exists"}
	}
	imapConn := connFromParam(c.P["IMAP"])
	smtpConn := connFromParam(c.P["SMTP"])
	sieveConn := connFromParam(c.P["Sieve"])
	if imapConn.Host == "" && smtpConn.Host == "" {
		return false, nil
	}
	imapConn.Host = strings.TrimSpace(imapConn.Host)
	smtpConn.Host = strings.TrimSpace(smtpConn.Host)
	sieveConn.Host = strings.TrimSpace(sieveConn.Host)

	white := ""
	if w, ok := c.P["whiteList"].(string); ok {
		white = strings.TrimSpace(w)
	}
	out := map[string]any{
		"IMAP":      imapConn,
		"SMTP":      smtpConn,
		"Sieve":     sieveConn,
		"whiteList": white,
	}
	b, err := json.MarshalIndent(out, "", "    ")
	if err != nil {
		return false, nil
	}
	if err := s.Domains.SaveFile(name, b); err != nil {
		return false, nil
	}
	return true, nil
}

func (s *Server) DoAdminDomainDelete(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	name := c.paramStr("name")
	if name == "" {
		return false, nil
	}
	ok := s.Domains.DeleteAll(name)
	// PHP: Delete() calls Disable($name, !$bResult)
	if ok {
		s.Domains.SetDisabled(name, false)
	}
	return ok, nil
}

func (s *Server) DoAdminDomainDisable(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	name := c.paramStr("name")
	if name == "" {
		return false, nil
	}
	return s.Domains.SetDisabled(name, paramBool(c.P, "disabled")), nil
}

func (s *Server) DoAdminDomainAliasSave(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	name := strings.ToLower(strings.TrimSpace(c.paramStr("name")))
	alias := strings.ToLower(strings.TrimSpace(c.paramStr("alias")))
	if name == "" || alias == "" {
		return false, nil
	}
	if s.Domains.Get(name) != nil {
		return nil, &APIError{notifDomainExists, "Domain already exists"}
	}
	if err := s.Domains.SaveAlias(name, alias); err != nil {
		return false, nil
	}
	return true, nil
}

// DoAdminDomainMatch resolves login credentials against the domain config.
func (s *Server) DoAdminDomainMatch(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	email := strings.TrimSpace(c.paramStr("username"))
	if email == "" {
		return map[string]any{"email": "", "login": "", "name": nil, "whitelist": nil}, nil
	}
	if !strings.Contains(email, "@") {
		host := c.R.Host
		if h, err := url.Parse(c.R.Referer()); err == nil && h.Host != "" {
			host = h.Hostname()
		}
		host = strings.TrimPrefix(strings.ToLower(host), "www.")
		dd := s.Cfg.Eng.GetStr("login", "default_domain", "")
		switch strings.ToLower(dd) {
		case "http_host", "server_name":
			dd = host
		}
		if dd == "" && s.Cfg.Eng.GetBool("login", "determine_user_domain", false) {
			dd = host
		}
		if dd != "" {
			email += "@" + dd
		}
	}
	dom := s.Domains.Resolve(email)
	res := map[string]any{"email": email, "login": email, "name": nil, "whitelist": nil}
	if dom != nil {
		res["name"] = dom.Name
		res["login"] = imapLoginName(email, dom.IMAP)
		res["whitelist"] = domainWhitelisted(dom, email)
	}
	return res, nil
}

// domainWhitelisted mirrors Model\Domain::ValidateWhiteList.
func domainWhitelisted(dom *config.Domain, email string) bool {
	w := strings.TrimSpace(string(dom.WhiteList))
	if w == "" || w == `""` {
		return true
	}
	w = strings.Trim(w, `"`)
	email = strings.ToLower(email)
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	userPart := email[:at]
	userDomain := email[at:]
	for _, item := range strings.FieldsFunc(w, func(r rune) bool { return r == ' ' || r == ';' || r == ',' || r == '\n' }) {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == email || item == userPart || item == userDomain {
			return true
		}
	}
	return false
}

// --- AdminDomainTest ---

func imapCapSetToStrings(cs imap.CapSet) []string {
	res := make([]string, 0, len(cs))
	for cap := range cs {
		res = append(res, string(cap))
	}
	return res
}

func imapTest(conn config.Conn, user, pass string, globalVerify bool) (connectCapa, authCapa []string, errMsg string) {
	addr := net.JoinHostPort(conn.Host, strconv.Itoa(conn.Port))
	verify := globalVerify
	if conn.SSL.VerifyPeer != nil {
		verify = *conn.SSL.VerifyPeer
	}
	tlsCfg := &tls.Config{ServerName: conn.Host}
	if !verify {
		tlsCfg.InsecureSkipVerify = true
	}
	opts := &imapclient.Options{TLSConfig: tlsCfg, Dialer: &net.Dialer{Timeout: 15 * time.Second}}
	var cl *imapclient.Client
	var err error
	switch conn.Type {
	case 1:
		cl, err = imapclient.DialTLS(addr, opts)
	case 2:
		cl, err = imapclient.DialStartTLS(addr, opts)
	default:
		cl, err = imapclient.DialInsecure(addr, opts)
	}
	if err != nil {
		return nil, nil, err.Error()
	}
	defer cl.Close()
	if cs, cerr := cl.Capability().Wait(); cerr == nil {
		connectCapa = imapCapSetToStrings(cs)
	}
	if user != "" {
		if err := cl.Login(user, pass).Wait(); err != nil {
			return connectCapa, nil, err.Error()
		}
		if cs, cerr := cl.Capability().Wait(); cerr == nil {
			authCapa = imapCapSetToStrings(cs)
		}
	}
	return connectCapa, authCapa, ""
}

var smtpKnownExts = []string{"STARTTLS", "AUTH", "HELP", "INPIPELINING", "ENHANCEDSTATUSCODES",
	"8BITMIME", "SMTPUTF8", "SIZE", "BINARYMIME", "CHUNKING", "DSN"}

func smtpTest(conn config.Conn, user, pass string, globalVerify bool) (connectCapa, authCapa []string, errMsg string) {
	addr := net.JoinHostPort(conn.Host, strconv.Itoa(conn.Port))
	verify := globalVerify
	if conn.SSL.VerifyPeer != nil {
		verify = *conn.SSL.VerifyPeer
	}
	tlsCfg := &tls.Config{ServerName: conn.Host, MinVersion: tls.VersionTLS12}
	if !verify {
		tlsCfg.InsecureSkipVerify = true
	}
	var cl *gosmtp.Client
	var err error
	switch conn.Type {
	case 1:
		cl, err = gosmtp.DialTLS(addr, tlsCfg)
	case 2:
		cl, err = gosmtp.DialStartTLS(addr, tlsCfg)
	default:
		cl, err = gosmtp.Dial(addr)
	}
	if err != nil {
		return nil, nil, err.Error()
	}
	defer cl.Close()
	probe := func() []string {
		var caps []string
		for _, ext := range smtpKnownExts {
			if ok, args := cl.Extension(ext); ok {
				if args != "" {
					caps = append(caps, ext+" "+args)
				} else {
					caps = append(caps, ext)
				}
			}
		}
		return caps
	}
	connectCapa = probe()
	if user != "" {
		if err := cl.Auth(sasl.NewPlainClient("", user, pass)); err != nil {
			return connectCapa, nil, err.Error()
		}
		authCapa = probe()
	}
	return connectCapa, authCapa, ""
}

func (s *Server) DoAdminDomainTest(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	imapConn := connFromParam(c.P["IMAP"])
	smtpConn := connFromParam(c.P["SMTP"])
	sieveConn := connFromParam(c.P["Sieve"])
	if imapConn.Host == "" && imapConn.Port == 0 {
		imapConn = config.Conn{Host: "test.example.com", Port: 993, Type: 1}
	}
	user, pass := "", ""
	if a, ok := c.P["auth"].(map[string]any); ok {
		user, _ = a["user"].(string)
		pass, _ = a["pass"].(string)
	}

	imapResult := map[string]any{}
	imapOK := false
	imapErr := ""
	if imapConn.Host != "" {
		cc, ac, e := imapTest(s.applyHostOverride(imapConn), user, pass, s.Cfg.VerifyCertificate)
		imapOK = e == ""
		imapErr = e
		imapResult["connectCapa"] = cc
		if ac != nil {
			imapResult["authCapa"] = ac
		}
	} else {
		imapErr = "no imap host"
	}

	smtpResult := map[string]any{}
	smtpOK := false
	smtpErr := ""
	usePhpMail := smtpConn.UsePhpMail != nil && *smtpConn.UsePhpMail
	if usePhpMail {
		smtpErr = "PHP mail() is not supported in the Go port"
	} else if smtpConn.Host != "" {
		cc, ac, e := smtpTest(s.applyHostOverride(smtpConn), user, pass, s.Cfg.VerifyCertificate)
		smtpOK = e == ""
		smtpErr = e
		smtpResult["connectCapa"] = cc
		if ac != nil {
			smtpResult["authCapa"] = ac
		}
	} else {
		smtpErr = "no smtp host"
	}

	sieveOK := true
	sieveErr := ""
	sieveResult := map[string]any{}
	if sieveConn.Enabled != nil && *sieveConn.Enabled {
		sieveOK = false
		sieveErr = "ManageSieve is not supported in the Go port (maddy has no sieve engine)"
	}

	return map[string]any{
		"Imap":        boolOrErr(imapOK, imapErr),
		"Smtp":        boolOrErr(smtpOK, smtpErr),
		"Sieve":       boolOrErr(sieveOK, sieveErr),
		"ImapResult":  imapResult,
		"SmtpResult":  smtpResult,
		"SieveResult": sieveResult,
	}, nil
}

func boolOrErr(ok bool, errMsg string) any {
	if ok {
		return true
	}
	if errMsg == "" {
		errMsg = "failed"
	}
	return errMsg
}

// --- Autoconfig (RainLoop\Providers\Domain\Autoconfig parity) ---

func (s *Server) DoAdminDomainAutoconfig(c *Ctx) (any, error) {
	if err := c.requireAdmin(); err != nil {
		return nil, err
	}
	domain := strings.ToLower(strings.TrimSpace(c.paramStr("domain")))
	if domain == "" {
		return false, nil
	}
	email := "test@" + domain
	cfg := autoconfigDiscover(email)
	return map[string]any{"email": email, "config": cfg}, nil
}

type acServer struct {
	Type           string `xml:"type,attr"`
	Hostname       string `xml:"hostname"`
	Port           string `xml:"port"`
	SocketType     string `xml:"socketType"`
	Authentication string `xml:"authentication"`
	Username       string `xml:"username"`
}

type acClientConfig struct {
	XMLName       xml.Name `xml:"clientConfig"`
	EmailProvider struct {
		Domain         string     `xml:"domain,attr"`
		IncomingServer []acServer `xml:"incomingServer"`
		OutgoingServer []acServer `xml:"outgoingServer"`
	} `xml:"emailProvider"`
}

var acHTTP = &http.Client{Timeout: 8 * time.Second}

func autoconfigDiscover(email string) map[string]any {
	domain := email
	if at := strings.Index(email, "@"); at >= 0 {
		domain = strings.ToLower(email[at+1:])
	}
	if res := autoconfigResolve(domain, email); res != nil {
		return res
	}
	if res := autodiscoverPOX(domain); res != nil {
		return res
	}
	return srvRecords(domain)
}

func autoconfigResolve(domain, email string) map[string]any {
	urls := []string{
		fmt.Sprintf("https://autoconfig.%s/.well-known/mail-v1.xml?emailaddress=%s", domain, url.QueryEscape(email)),
		fmt.Sprintf("https://%s/.well-known/autoconfig/mail/config-v1.1.xml", domain),
		fmt.Sprintf("http://autoconfig.%s/mail/config-v1.1.xml", domain),
		fmt.Sprintf("https://autoconfig.thunderbird.net/v1.1/%s", domain),
	}
	for _, u := range urls {
		body := httpGet(u)
		if body == "" || !strings.Contains(body, "<clientConfig") {
			continue
		}
		var cc acClientConfig
		if err := xml.Unmarshal([]byte(body), &cc); err != nil {
			continue
		}
		var incoming, outgoing []any
		for _, srv := range cc.EmailProvider.IncomingServer {
			if srv.Type == "imap" {
				incoming = append(incoming, map[string]any{"@attributes": map[string]any{"type": srv.Type}, "hostname": srv.Hostname, "port": srv.Port, "socketType": srv.SocketType, "authentication": srv.Authentication, "username": srv.Username})
			}
		}
		for _, srv := range cc.EmailProvider.OutgoingServer {
			if srv.Type == "smtp" {
				outgoing = append(outgoing, map[string]any{"@attributes": map[string]any{"type": srv.Type}, "hostname": srv.Hostname, "port": srv.Port, "socketType": srv.SocketType, "authentication": srv.Authentication, "username": srv.Username})
			}
		}
		if incoming == nil {
			incoming = []any{}
		}
		if outgoing == nil {
			outgoing = []any{}
		}
		return map[string]any{
			"domain":         cc.EmailProvider.Domain,
			"incomingServer": incoming,
			"outgoingServer": outgoing,
			"canonical":      u,
		}
	}
	return nil
}

type poxResponse struct {
	XMLName  xml.Name `xml:"Autodiscover"`
	Response struct {
		Account struct {
			AccountType string `xml:"AccountType"`
			Protocol    []struct {
				Type      string `xml:"Type"`
				Server    string `xml:"Server"`
				Port      string `xml:"Port"`
				SSL       string `xml:"SSL"`
				LoginName string `xml:"LoginName"`
			} `xml:"Protocol"`
		} `xml:"Account"`
	} `xml:"Response"`
}

func autodiscoverPOX(domain string) map[string]any {
	hosts := []string{"https://" + domain, "https://autodiscover." + domain, "http://autodiscover." + domain}
	if _, recs, err := net.LookupSRV("autodiscover", "tcp", domain); err == nil {
		for _, rec := range recs {
			target := strings.TrimSuffix(rec.Target, ".")
			switch rec.Port {
			case 443:
				hosts = append([]string{"https://" + target}, hosts...)
			case 80:
				hosts = append([]string{"http://" + target}, hosts...)
			default:
				hosts = append([]string{fmt.Sprintf("https://%s:%d", target, rec.Port)}, hosts...)
			}
		}
	}
	email := "autodiscover@" + domain
	reqBody := `<?xml version="1.0" encoding="utf-8" ?>
<Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/requestschema/2006">
	<Request>
		<AcceptableResponseSchema>http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a</AcceptableResponseSchema>
		<EMailAddress>` + email + `</EMailAddress>
	</Request>
</Autodiscover>`
	for _, h := range hosts {
		u := h + "/autodiscover/autodiscover.xml"
		resp, err := acHTTP.Post(u, "application/xml", strings.NewReader(reqBody))
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		resp.Body.Close()
		var pox poxResponse
		if err := xml.Unmarshal(body, &pox); err != nil {
			continue
		}
		if strings.ToLower(pox.Response.Account.AccountType) != "email" || len(pox.Response.Account.Protocol) == 0 {
			continue
		}
		var incoming, outgoing []any
		for _, p := range pox.Response.Account.Protocol {
			port, _ := strconv.Atoi(p.Port)
			entry := map[string]any{"hostname": p.Server, "port": p.Port}
			switch strings.ToUpper(p.Type) {
			case "IMAP":
				entry["socketType"] = ""
				if strings.EqualFold(p.SSL, "on") {
					if port == 993 {
						entry["socketType"] = "SSL"
					} else {
						entry["socketType"] = "STARTTLS"
					}
				}
				entry["authentication"] = "password-cleartext"
				entry["username"] = map[bool]string{true: "%EMAILADDRESS%"}[p.LoginName == email]
				incoming = append(incoming, entry)
			case "SMTP":
				entry["socketType"] = ""
				if port == 587 {
					entry["socketType"] = "STARTTLS"
				} else if strings.EqualFold(p.SSL, "on") {
					entry["socketType"] = "SSL"
				}
				entry["authentication"] = "password-cleartext"
				entry["username"] = map[bool]string{true: "%EMAILADDRESS%"}[p.LoginName == email]
				outgoing = append(outgoing, entry)
			}
		}
		if incoming == nil {
			incoming = []any{}
		}
		if outgoing == nil {
			outgoing = []any{}
		}
		return map[string]any{"incomingServer": incoming, "outgoingServer": outgoing, "canonical": u}
	}
	return nil
}

func srvRecords(domain string) map[string]any {
	lookup := func(service string) (string, int, bool) {
		_, recs, err := net.LookupSRV(service, "tcp", domain)
		if err != nil || len(recs) == 0 {
			return "", 0, false
		}
		return strings.TrimSuffix(recs[0].Target, "."), int(recs[0].Port), true
	}
	target, port, ok := lookup("submissions")
	if !ok {
		target, port, ok = lookup("submission")
	}
	if !ok {
		return nil
	}
	res := map[string]any{
		"incomingServer": []any{},
		"outgoingServer": map[string]any{
			"hostname": target, "port": port,
			"socketType":       map[int]string{587: "STARTTLS", 465: "SSL"}[port],
			"authentication":   "password-cleartext",
			"username":         "%EMAILADDRESS%",
		},
	}
	itarget, iport, iok := lookup("imaps")
	if !iok {
		itarget, iport, iok = lookup("imap")
	}
	if iok {
		res["incomingServer"] = []any{map[string]any{
			"hostname": itarget, "port": iport,
			"socketType":     map[int]string{993: "SSL"}[iport],
			"authentication": "password-cleartext",
			"username":       "%EMAILADDRESS%",
		}}
		return res
	}
	return nil
}

func httpGet(u string) string {
	resp, err := acHTTP.Get(u)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	return string(b)
}
