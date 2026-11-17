package api

// S/MIME actions — RainLoop\Actions\SMime trait parity. Crypto runs through
// the openssl CLI (internal/smimex); the certificate store lives at
// <main account dir>/.smime exactly like PHP (StorageType::ROOT + '/.smime').
// Called by the 3.0.1 frontend: SMimeGetCertificates, SMimeCreateCertificate,
// SMimeImportCertificate, SMimeExportPrivateKey (identity popup / security
// settings) and SMimeDecryptMessage, SMimeVerifyMessage (message view).

import (
	"path/filepath"
	"regexp"
	"strings"

	"smgo/internal/smimex"
)

// PHP smimePartIdParam: only a section number (1, 1.2.3) or TEXT may enter a
// FETCH section bracket.
var reSmimePartId = regexp.MustCompile(`^(TEXT|[1-9][0-9]*(\.[1-9][0-9]*)*)$`)

var reSmimeSignedType = regexp.MustCompile(`smime-type=["']?signed-data`)

func (s *Server) smimePartId(c *Ctx, key string) (string, error) {
	v := strings.TrimSpace(c.paramStr(key))
	if v != "" && !reSmimePartId.MatchString(v) {
		return "", &APIError{NotifInvalidInput, "Invalid input argument"}
	}
	return v, nil
}

// smimeStore opens the main-account certificate store (PHP SMIME()).
func (s *Server) smimeStore(c *Ctx) (*smimex.SMime, error) {
	main := s.pgpMain(c)
	if main == nil {
		return nil, &APIError{NotifInvalidToken, "Auth error"}
	}
	sm, err := smimex.New(filepath.Join(main.StoreDir, ".smime"))
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return sm, nil
}

// DoSMimeGetCertificates — SMIME()->certificates() (cached listing).
func (s *Server) DoSMimeGetCertificates(c *Ctx) (any, error) {
	sm, err := s.smimeStore(c)
	if err != nil {
		return nil, err
	}
	return sm.Certificates(false)
}

// DoSMimeCreateCertificate — Certificate::createSelfSigned. Defaults CN/email
// from the CURRENT account (PHP getAccountFromToken), store is the main one.
func (s *Server) DoSMimeCreateCertificate(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	sm, err := s.smimeStore(c)
	if err != nil {
		return nil, err
	}
	name := c.paramStr("name")
	if name == "" {
		name = acc.Name
	}
	email := c.paramStr("email")
	if email == "" {
		email = acc.Email
	}
	pkey, x509, err := sm.CreateCertificate(name, email, c.paramStr("privateKey"), c.paramStr("passphrase"))
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return map[string]any{"pkey": pkey, "x509": x509}, nil
}

// DoSMimeExportPrivateKey — setPrivateKey(old) + exportPrivateKey(new).
// Result is the re-exported PEM string (frontend stores it as identity smimeKey).
func (s *Server) DoSMimeExportPrivateKey(c *Ctx) (any, error) {
	sm, err := s.smimeStore(c)
	if err != nil {
		return nil, err
	}
	out, err := sm.ExportPrivateKey(c.paramStr("privateKey"),
		c.paramStr("oldPassphrase"), c.paramStr("newPassphrase"))
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	return out, nil
}

// DoSMimeImportCertificate — storeCertificate(pem).
func (s *Server) DoSMimeImportCertificate(c *Ctx) (any, error) {
	sm, err := s.smimeStore(c)
	if err != nil {
		return nil, err
	}
	return sm.StoreCertificate(c.paramStr("pem")), nil
}

// fetchSmimePartBody reproduces MailSo Imap Commands::FetchMessagePart:
// BODY.PEEK[part.MIME] + BODY.PEEK[part] (or HEADER + TEXT).
func fetchSmimePartBody(s *Server, acc *Account, folder string, uid uint32, partId string) (string, error) {
	cl, _, err := s.dialAccount(acc)
	if err != nil {
		return "", &APIError{NotifMailServerError, err.Error()}
	}
	defer cl.Close()
	if partId == "TEXT" || partId == "" {
		// PHP: BODY.PEEK[] = whole message (root part); TEXT = HEADER + body
		// which is the whole message as well.
		buf, err := cl.FetchRaw(folder, uid)
		if err != nil {
			return "", &APIError{NotifCantGetMessage, err.Error()}
		}
		for _, bs := range buf.BodySection {
			return string(bs.Bytes), nil
		}
		return "", &APIError{NotifCantGetMessage, "empty"}
	}
	mimeHdr, err := cl.FetchPeekPart(folder, uid, partId, true)
	if err != nil {
		return "", &APIError{NotifCantGetMessage, err.Error()}
	}
	body, err := cl.FetchPeekPart(folder, uid, partId, false)
	if err != nil {
		return "", &APIError{NotifCantGetMessage, err.Error()}
	}
	return string(mimeHdr) + string(body), nil
}

// DoSMimeDecryptMessage — decrypt an enveloped-data part with the identity's
// certificate + private key; if the decrypted payload is itself signed,
// verify it and return the inner body.
func (s *Server) DoSMimeDecryptMessage(c *Ctx) (any, error) {
	acc, err := c.requireAccount()
	if err != nil {
		return nil, err
	}
	partId, err := s.smimePartId(c, "partId")
	if err != nil {
		return nil, err
	}
	sm, err := s.smimeStore(c)
	if err != nil {
		return nil, err
	}
	sBody, err := fetchSmimePartBody(s, acc, c.paramStr("folder"),
		uint32(c.paramInt("uid", 0)), partId)
	if err != nil {
		return nil, err
	}
	out, err := sm.Decrypt(sBody, c.paramStr("certificate"),
		c.paramStr("privateKey"), c.paramStr("passphrase"))
	if err != nil {
		return nil, &APIError{NotifUnknownError, err.Error()}
	}
	if out == "" {
		return false, nil
	}
	res := map[string]any{"data": out}
	if strings.Contains(out, "multipart/signed") || reSmimeSignedType.MatchString(out) {
		body, success, verr := sm.Verify(out, true)
		if verr != nil {
			return nil, &APIError{NotifUnknownError, verr.Error()}
		}
		res["signed"] = map[string]any{"success": success}
		if body != "" {
			res["data"] = body
		}
	}
	return res, nil
}

// DoSMimeVerifyMessage — verify a signed part (bodyPart given by the client
// from its own raw parse, or fetched by partId) and auto-import any
// certificates embedded in the signature part.
func (s *Server) DoSMimeVerifyMessage(c *Ctx) (any, error) {
	partId, err := s.smimePartId(c, "partId")
	if err != nil {
		return nil, err
	}
	sigPartId, err := s.smimePartId(c, "sigPartId")
	if err != nil {
		return nil, err
	}
	sm, err := s.smimeStore(c)
	if err != nil {
		return nil, err
	}
	bodyPart := c.paramStr("bodyPart")
	if bodyPart == "" && partId != "" {
		acc, aerr := c.requireAccount()
		if aerr != nil {
			return nil, aerr
		}
		bodyPart, aerr = fetchSmimePartBody(s, acc, c.paramStr("folder"),
			uint32(c.paramInt("uid", 0)), partId)
		if aerr != nil {
			return nil, aerr
		}
	}
	detached := paramBool(c.P, "detached")
	body, success, verr := sm.Verify(bodyPart, !detached)
	if verr != nil {
		return nil, &APIError{NotifUnknownError, verr.Error()}
	}

	// Import the certificates embedded in the signature automatically
	// (PHP: openssl_pkcs7_read of the sig part → storeCertificate each).
	sigBody := c.paramStr("sigPart")
	if sigBody == "" {
		fetchId := sigPartId
		if fetchId == "" {
			fetchId = partId
		}
		if fetchId != "" {
			acc, aerr := c.requireAccount()
			if aerr == nil {
				cl, _, derr := s.dialAccount(acc)
				if derr == nil {
					raw, ferr := cl.FetchPeekPart(c.paramStr("folder"),
						uint32(c.paramInt("uid", 0)), fetchId, false)
					cl.Close()
					if ferr == nil {
						sigBody = string(raw)
					}
				}
			}
		}
	}
	if strings.TrimSpace(sigBody) != "" {
		for _, cert := range sm.ExtractCertificates(strings.TrimSpace(sigBody)) {
			sm.StoreCertificate(cert)
		}
	}

	var bodyOut any
	if body != "" {
		bodyOut = body
	}
	return map[string]any{"body": bodyOut, "success": success}, nil
}
