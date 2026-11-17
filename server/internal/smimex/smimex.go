// Package smimex implements SnappyMail's S/MIME backend (SnappyMail\SMime\
// OpenSSL + Certificate) on top of the openssl CLI (same library PHP's
// openssl_* wraps) plus Go crypto/x509 for the certificate listing.
//
// Storage layout mirrors PHP: <homedir>/*.crt (PEM certs named by
// subjectKeyIdentifier hex), *.key (PEM keys), certificates.json cache.
package smimex

import (
	"context"
	"crypto/md5"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// caCertPEM/caKeyPEM hold the SnappyMail bundled CA (the release ships
// app/libraries/snappymail/smime/snappymail.{crt,key}). Loaded at startup via
// SetCA from the release dir — deliberately NOT embedded, so the CA private
// key never lives in this repository.
var caCertPEM, caKeyPEM string

// SetCA loads the bundled SnappyMail CA material from the release tree.
func SetCA(crtPath, keyPath string) error {
	c, err := os.ReadFile(crtPath)
	if err != nil {
		return err
	}
	k, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	caCertPEM, caKeyPEM = string(c), string(k)
	return nil
}

// minimal config replicating the snappymail_req / snappymail_ca sections
// of the bundled openssl.cnf
const cnfTemplate = `[req]
distinguished_name = req_dn
req_extensions = snappymail_req
string_mask = utf8only

[ req_dn ]

[ snappymail_req ]
basicConstraints = CA:FALSE
keyUsage = nonRepudiation, digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth, emailProtection
subjectAltName = email:copy

[ snappymail_ca ]
basicConstraints = critical,CA:true
keyUsage = nonRepudiation, digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth, emailProtection
subjectAltName = email:copy
subjectKeyIdentifier = hash
authorityKeyIdentifier = keyid:always,issuer
`

// FindBinary locates the openssl executable.
func FindBinary() string {
	if p := os.Getenv("SMGO_OPENSSL"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("openssl"); err == nil {
		return p
	}
	for _, p := range []string{"/usr/bin/openssl", "/usr/local/bin/openssl", "/opt/local/bin/openssl"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// SMime is one certificate store bound to a homedir.
type SMime struct {
	binary  string
	homedir string
	msys    bool
}

// Supported reports whether an openssl binary is available.
func Supported() bool { return FindBinary() != "" }

// New prepares the .smime homedir (PHP SMime trait SMIME()).
func New(homedir string) (*SMime, error) {
	bin := FindBinary()
	if bin == "" {
		return nil, fmt.Errorf("openssl binary not found")
	}
	homedir = strings.TrimRight(homedir, `/\`)
	if err := os.MkdirAll(homedir, 0o700); err != nil {
		return nil, fmt.Errorf("smime homedir '%s' not writable", homedir)
	}
	return &SMime{binary: bin, homedir: homedir,
		msys: strings.Contains(strings.ToLower(filepath.ToSlash(bin)), "/usr/bin/")}, nil
}

func (sm *SMime) path(p string) string {
	if sm.msys {
		p = filepath.ToSlash(p)
		if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) {
			return "/" + strings.ToLower(p[:1]) + p[2:]
		}
	}
	return filepath.ToSlash(p)
}

// run executes openssl with temp-file stdio (MSYS handle-inheritance safety).
func (sm *SMime) run(args []string, stdin []byte) (string, string, error) {
	inF, _ := os.CreateTemp("", "smgo-smi-in-*")
	outF, _ := os.CreateTemp("", "smgo-smi-out-*")
	errF, _ := os.CreateTemp("", "smgo-smi-err-*")
	defer func() { os.Remove(inF.Name()); os.Remove(outF.Name()); os.Remove(errF.Name()) }()
	if stdin != nil {
		_, _ = inF.Write(stdin)
	}
	inF.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, sm.binary, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	fi, _ := os.Open(inF.Name())
	defer fi.Close()
	fo, _ := os.OpenFile(outF.Name(), os.O_RDWR, 0o600)
	defer fo.Close()
	fe, _ := os.OpenFile(errF.Name(), os.O_RDWR, 0o600)
	defer fe.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = fi, fo, fe
	err := cmd.Run()
	so, _ := os.ReadFile(outF.Name())
	se, _ := os.ReadFile(errF.Name())
	return string(so), string(se), err
}

func writeTmp(pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", err
	}
	f.Close()
	return f.Name(), nil
}

// ---------------------------------------------------------------- listing

// CertShort mirrors the certificates() element.
type CertShort struct {
	File         string  `json:"file"`
	ID           string  `json:"id"`
	CN           string  `json:"CN"`
	EmailAddress string  `json:"emailAddress"`
	ValidTo      int64   `json:"validTo_time_t"`
	SMimeSign    bool    `json:"smimesign"`
	SMimeEncrypt bool    `json:"smimeencrypt"`
	PrivateKey   *string `json:"privateKey"`
}

func certID(c *x509.Certificate) string {
	if len(c.SubjectKeyId) > 0 {
		return hex.EncodeToString(c.SubjectKeyId)
	}
	// PHP fallback: $data['hash'] = X509_subject_name_hash_old =
	// first 4 bytes of MD5(subject DER), little-endian hex
	h := md5.Sum(c.RawSubject)
	return fmt.Sprintf("%08x", uint32(h[0])|uint32(h[1])<<8|uint32(h[2])<<16|uint32(h[3])<<24)
}

const oidEmailProtection = "1.3.6.1.5.5.7.3.4"

var oidEmailAddressStr = "1.2.840.113549.1.9.1"

func certPurposes(c *x509.Certificate) (sign, encrypt bool) {
	ku := c.KeyUsage
	hasEKU := len(c.ExtKeyUsage) > 0 || len(c.UnknownExtKeyUsage) > 0
	emailProt := !hasEKU
	for _, e := range c.ExtKeyUsage {
		if e == x509.ExtKeyUsageEmailProtection || e == x509.ExtKeyUsageAny || e == x509.ExtKeyUsageServerAuth || e == x509.ExtKeyUsageClientAuth {
			emailProt = true
		}
	}
	for _, o := range c.UnknownExtKeyUsage {
		if o.String() == oidEmailProtection || o.String() == "1.3.6.1.5.5.7.3.1" || o.String() == "1.3.6.1.5.5.7.3.2" || o.String() == "2.5.29.37.0" {
			emailProt = true
		}
	}
	sign = (ku == 0 || ku&(x509.KeyUsageDigitalSignature|x509.KeyUsageContentCommitment) != 0) && emailProt
	encrypt = (ku == 0 || ku&(x509.KeyUsageKeyEncipherment|x509.KeyUsageDataEncipherment) != 0) && emailProt
	return
}

// Certificates mirrors OpenSSL::certificates() with the JSON cache.
func (sm *SMime) Certificates(force bool) ([]CertShort, error) {
	cache := filepath.Join(sm.homedir, "certificates.json")
	if !force {
		if b, err := os.ReadFile(cache); err == nil {
			var res []CertShort
			if json.Unmarshal(b, &res) == nil {
				return res, nil
			}
		}
	}
	type pkeyEntry struct {
		name string
		pub  interface{ Equal(any) bool }
	}
	var keys []pkeyEntry
	if fs, _ := filepath.Glob(filepath.Join(sm.homedir, "*.key")); fs != nil {
		for _, f := range fs {
			b, err := os.ReadFile(f)
			if err != nil || !strings.Contains(string(b), "-----BEGIN PRIVATE KEY-----") {
				continue
			}
			k, err := parsePrivateKeyPEM(b, "")
			if err != nil {
				continue
			}
			keys = append(keys, pkeyEntry{filepath.Base(f), k.(interface{ Equal(any) bool })})
		}
	}
	res := []CertShort{}
	fs, _ := filepath.Glob(filepath.Join(sm.homedir, "*.crt"))
	for _, f := range fs {
		name := filepath.Base(f)
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		c, err := parseCertPEM(b)
		if err != nil {
			continue
		}
		id := certID(c)
		if name != id+".crt" {
			if os.Rename(f, filepath.Join(sm.homedir, id+".crt")) == nil {
				name = id + ".crt"
			}
		}
		sign, enc := certPurposes(c)
		short := CertShort{
			File: name, ID: id, CN: c.Subject.CommonName,
			EmailAddress: "", ValidTo: c.NotAfter.Unix(),
			SMimeSign: sign, SMimeEncrypt: enc, PrivateKey: nil,
		}
		if len(c.EmailAddresses) > 0 {
			short.EmailAddress = c.EmailAddresses[0]
		} else {
			// emailAddress in subject (not SAN): Go puts it in EmailAddresses
			// only via subject parsing since 1.15? fall back to ExtraNames
			for _, n := range c.Subject.ExtraNames {
				if n.Type.String() == oidEmailAddressStr {
					short.EmailAddress, _ = n.Value.(string)
				}
			}
		}
		for _, k := range keys {
			if k.pub.Equal(c.PublicKey) {
				kk := k.name
				short.PrivateKey = &kk
				break
			}
		}
		res = append(res, short)
	}
	if b, err := json.Marshal(res); err == nil {
		_ = os.WriteFile(cache, b, 0o600)
	}
	return res, nil
}

// StoreCertificate mirrors OpenSSL::storeCertificate.
func (sm *SMime) StoreCertificate(certificate string) bool {
	c, err := parseCertPEM([]byte(certificate))
	if err != nil {
		return false
	}
	id := certID(c)
	file := filepath.Join(sm.homedir, id+".crt")
	if _, err := os.Stat(file); err == nil {
		return true // already imported
	}
	if err := os.WriteFile(file, []byte(certificate), 0o600); err != nil {
		return false
	}
	_, _ = sm.Certificates(true)
	return true
}

// GetCertificate reads a stored cert by filename.
func (sm *SMime) GetCertificate(filename string) (string, error) {
	b, err := os.ReadFile(filepath.Join(sm.homedir, filepath.Base(filename)))
	return string(b), err
}

// ---------------------------------------------------------------- parsing helpers

func parseCertPEM(b []byte) (*x509.Certificate, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("not a PEM certificate")
	}
	return x509.ParseCertificate(blk.Bytes)
}

func parsePrivateKeyPEM(b []byte, passphrase string) (any, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, fmt.Errorf("not a PEM key")
	}
	if strings.Contains(blk.Type, "ENCRYPTED") {
		if passphrase == "" {
			return nil, fmt.Errorf("key is encrypted")
		}
		// legacy PEM encryption (DEK-Info) — x509.DecryptPEMBlock is
		// deprecated but matches PHP behavior for legacy keys; PKCS#8 v1
		// PBES2 is handled via openssl CLI in ImportKey instead.
		dec, err := x509.DecryptPEMBlock(blk, []byte(passphrase)) //nolint:staticcheck
		if err != nil {
			return nil, err
		}
		return parseKeyDER(dec)
	}
	return parseKeyDER(blk.Bytes)
}

func parseKeyDER(der []byte) (any, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	return x509.ParseECPrivateKey(der)
}

// ExportPrivateKey loads a (possibly encrypted) PEM key and re-exports it.
// PHP parity: setPrivateKey(oldPass) then exportPrivateKey(newPass). PHP's
// openssl_pkey_export encrypts with legacy RC2-40 PEM when a passphrase is
// given — a format the frontend's smimeKeyEncrypted() check does not even
// recognize; we export encrypted keys as PKCS#8 (AES-256, OpenSSL 3 default)
// so "-----BEGIN ENCRYPTED PRIVATE KEY-----" matches the frontend regex.
// Empty newPassphrase exports plaintext PKCS#8.
func (sm *SMime) ExportPrivateKey(keyPEM, oldPassphrase, newPassphrase string) (string, error) {
	kF, _ := writeTmp("smgo-smi-exp-key-*", []byte(keyPEM))
	defer os.Remove(kF)
	args := []string{"pkey", "-inform", "PEM", "-in", sm.path(kF)}
	pa, rel := sm.passinArg(oldPassphrase)
	defer rel()
	args = append(args, pa...)
	out, se, err := sm.run(args, nil)
	if err != nil {
		return "", fmt.Errorf("OpenSSL setPrivateKey: %s", cleanOpenSSLErr(se, err))
	}
	if newPassphrase == "" {
		return out, nil
	}
	return sm.encryptPKCS8([]byte(out), newPassphrase)
}

// encryptPKCS8 re-writes a plaintext key as an encrypted PKCS#8 PEM.
func (sm *SMime) encryptPKCS8(keyPEM []byte, passphrase string) (string, error) {
	inF, _ := writeTmp("smgo-smi-p8in-*", keyPEM)
	defer os.Remove(inF)
	outF, _ := writeTmp("smgo-smi-p8out-*", nil)
	defer os.Remove(outF)
	pf, err := writeTmp("smgo-smi-p8pass-*", []byte(passphrase))
	if err != nil {
		return "", err
	}
	defer os.Remove(pf)
	_, se, err := sm.run([]string{"pkcs8", "-topk8", "-in", sm.path(inF),
		"-passout", "file:" + sm.path(pf),
		"-out", sm.path(outF)}, nil)
	if err != nil {
		return "", fmt.Errorf("OpenSSL exportPrivateKey: %s", cleanOpenSSLErr(se, err))
	}
	b, err := os.ReadFile(outF)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// escapeDNValue escapes a value for openssl -subj /Key=Value/ syntax.
func escapeDNValue(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `/`, `\/`, `,`, `\,`, `+`, `\+`, `"`, `'`)
	return r.Replace(s)
}

// CreateCertificate mirrors Certificate::createSelfSigned: RSA 4096 key
// (or reuse existing key material), CSR with snappymail_req extensions,
// signed by the bundled SnappyMail CA for 1185 days with snappymail_ca
// extensions. Returns plaintext PKCS#8 key PEM and certificate PEM.
func (sm *SMime) CreateCertificate(cn, email, existingKeyPEM, passphrase string) (string, string, error) {
	if caCertPEM == "" || caKeyPEM == "" {
		return "", "", fmt.Errorf("SnappyMail CA not loaded (release smime directory missing?)")
	}
	cnfF, err := writeTmp("smgo-smi-cnf-*.cnf", []byte(cnfTemplate))
	if err != nil {
		return "", "", err
	}
	defer os.Remove(cnfF)
	certF, err := writeTmp("smgo-smi-ca-*.crt", []byte(caCertPEM))
	if err != nil {
		return "", "", err
	}
	defer os.Remove(certF)
	keyCAF, err := writeTmp("smgo-smi-ca-*.key", []byte(caKeyPEM))
	if err != nil {
		return "", "", err
	}
	defer os.Remove(keyCAF)

	keyF := ""
	if existingKeyPEM != "" {
		// normalize (possibly encrypted) key to a plaintext temp file
		kF, _ := writeTmp("smgo-smi-gen-in-*", []byte(existingKeyPEM))
		defer os.Remove(kF)
		args := []string{"pkey", "-inform", "PEM", "-in", sm.path(kF)}
		pa, rel := sm.passinArg(passphrase)
		defer rel()
		args = append(args, pa...)
		out, se, err := sm.run(args, nil)
		if err != nil {
			return "", "", fmt.Errorf("OpenSSL pkey: %s", cleanOpenSSLErr(se, err))
		}
		keyF, _ = writeTmp("smgo-smi-gen-key-*", []byte(out))
	} else {
		keyF, _ = writeTmp("smgo-smi-gen-key-*", nil)
		_, se, err := sm.run([]string{"genrsa", "-out", sm.path(keyF), "4096"}, nil)
		if err != nil {
			os.Remove(keyF)
			return "", "", fmt.Errorf("OpenSSL genrsa: %s", cleanOpenSSLErr(se, err))
		}
	}
	defer os.Remove(keyF)

	subj := "/CN=" + escapeDNValue(cn)
	if email != "" {
		subj += "/emailAddress=" + escapeDNValue(email)
	}
	csrF, _ := writeTmp("smgo-smi-csr-*", nil)
	defer os.Remove(csrF)
	_, se, err := sm.run([]string{"req", "-new", "-key", sm.path(keyF),
		"-sha256", "-subj", subj, "-config", sm.path(cnfF),
		"-reqexts", "snappymail_req", "-out", sm.path(csrF)}, nil)
	if err != nil {
		return "", "", fmt.Errorf("OpenSSL csr: %s", cleanOpenSSLErr(se, err))
	}

	crtF, _ := writeTmp("smgo-smi-crt-*", nil)
	defer os.Remove(crtF)
	_, se, err = sm.run([]string{"x509", "-req", "-in", sm.path(csrF),
		"-CA", sm.path(certF), "-CAkey", sm.path(keyCAF), "-CAcreateserial",
		"-days", "1185", "-sha256",
		"-extfile", sm.path(cnfF), "-extensions", "snappymail_ca",
		"-out", sm.path(crtF)}, nil)
	if err != nil {
		return "", "", fmt.Errorf("OpenSSL sign: %s", cleanOpenSSLErr(se, err))
	}
	certPEM, _ := os.ReadFile(crtF)

	// PHP parity: when an existing key was supplied it is returned unchanged
	// (`$privateKey || openssl_pkey_export(...)` skips the export); a freshly
	// generated key is exported protected by the passphrase. PHP would use
	// legacy RC2-40 PEM; we emit PKCS#8 so the frontend's
	// smimeKeyEncrypted() regex ("ENCRYPTED PRIVATE KEY") recognizes it.
	if existingKeyPEM != "" {
		return existingKeyPEM, string(certPEM), nil
	}
	if passphrase == "" {
		p8F, _ := writeTmp("smgo-smi-p8-*", nil)
		defer os.Remove(p8F)
		_, se, err := sm.run([]string{"pkcs8", "-topk8", "-nocrypt",
			"-in", sm.path(keyF), "-out", sm.path(p8F)}, nil)
		if err != nil {
			return "", "", fmt.Errorf("OpenSSL export: %s", cleanOpenSSLErr(se, err))
		}
		keyPEM, _ := os.ReadFile(p8F)
		return string(keyPEM), string(certPEM), nil
	}
	keyPEM, err := sm.encryptPKCS8(mustReadFile(keyF), passphrase)
	if err != nil {
		return "", "", err
	}
	return keyPEM, string(certPEM), nil
}

func mustReadFile(p string) []byte {
	b, _ := os.ReadFile(p)
	return b
}

// ---------------------------------------------------------------- CLI ops

// passinArg returns ["-passin","file:<tmp>"] writing pass to a temp file.
func (sm *SMime) passinArg(pass string) ([]string, func()) {
	if pass == "" {
		return nil, func() {}
	}
	pf, err := writeTmp("smgo-smi-pass-*", []byte(pass))
	if err != nil {
		return nil, func() {}
	}
	return []string{"-passin", "file:" + sm.path(pf)}, func() { os.Remove(pf) }
}

// Decrypt decrypts an S/MIME enveloped part (PHP OpenSSL::decrypt).
// partMIME is the full MIME of the pkcs7-mime part (headers + base64).
func (sm *SMime) Decrypt(partMIME, certPEM, keyPEM, passphrase string) (string, error) {
	inF, _ := writeTmp("smgo-smi-dec-in-*", []byte(partMIME))
	cF, _ := writeTmp("smgo-smi-dec-cert-*", []byte(certPEM))
	kF, _ := writeTmp("smgo-smi-dec-key-*", []byte(keyPEM))
	defer func() { os.Remove(inF); os.Remove(cF); os.Remove(kF) }()
	args := []string{"smime", "-decrypt", "-inform", "SMIME", "-in", sm.path(inF),
		"-recip", sm.path(cF), "-inkey", sm.path(kF)}
	pa, rel := sm.passinArg(passphrase)
	defer rel()
	args = append(args, pa...)
	out, se, err := sm.run(args, nil)
	if err != nil {
		return "", fmt.Errorf("OpenSSL decrypt: %s", cleanOpenSSLErr(se, err))
	}
	return out, nil
}

// Verify verifies a signed S/MIME part (PHP OpenSSL::verify two-pass).
// opaque=true → pkcs7-mime (content extracted); false → multipart/signed.
func (sm *SMime) Verify(inputMIME string, opaque bool) (body string, success bool, err error) {
	// PHP parity: opaque pkcs7-mime payloads force the opaque path.
	if strings.Contains(inputMIME, "application/pkcs7-mime") ||
		strings.Contains(inputMIME, "application/x-pkcs7-mime") {
		opaque = true
	}
	inF, _ := writeTmp("smgo-smi-ver-in-*", []byte(inputMIME))
	defer os.Remove(inF)
	// pass 1: extract content regardless of signature validity
	var out string
	if opaque {
		outF, _ := writeTmp("smgo-smi-ver-out-*", nil)
		defer os.Remove(outF)
		_, se, err := sm.run([]string{"smime", "-verify", "-inform", "SMIME", "-in", sm.path(inF),
			"-nosigs", "-noverify", "-out", sm.path(outF)}, nil)
		if err != nil {
			return "", false, fmt.Errorf("OpenSSL verify: %s", cleanOpenSSLErr(se, err))
		}
		b, _ := os.ReadFile(outF)
		out = string(b)
	} else {
		_, se, err := sm.run([]string{"smime", "-verify", "-inform", "SMIME", "-in", sm.path(inF),
			"-nosigs", "-noverify"}, nil)
		if err != nil {
			return "", false, fmt.Errorf("OpenSSL verify: %s", cleanOpenSSLErr(se, err))
		}
	}
	// pass 2: the verdict (signature vs embedded signer cert, no CA check);
	// openssl smime -verify exits non-zero on verification failure.
	_, _, verr := sm.run([]string{"smime", "-verify", "-inform", "SMIME", "-in", sm.path(inF),
		"-noverify"}, nil)
	return out, verr == nil, nil
}

// Sign creates a detached PKCS#7 signature payload (base64, no PEM markers)
// over content (PHP OpenSSL::sign with PKCS7_DETACHED|PKCS7_BINARY).
func (sm *SMime) Sign(content []byte, certPEM, keyPEM, chainPEM, passphrase string) (string, error) {
	inF, _ := writeTmp("smgo-smi-sign-in-*", content)
	cF, _ := writeTmp("smgo-smi-sign-cert-*", []byte(certPEM))
	kF, _ := writeTmp("smgo-smi-sign-key-*", []byte(keyPEM))
	defer func() { os.Remove(inF); os.Remove(cF); os.Remove(kF) }()
	args := []string{"smime", "-sign", "-inform", "PEM", "-in", sm.path(inF),
		"-md", "sha256", "-binary", "-signer", sm.path(cF), "-inkey", sm.path(kF),
		"-outform", "PEM"}
	if chainPEM != "" {
		chF, _ := writeTmp("smgo-smi-sign-chain-*", []byte(chainPEM))
		defer os.Remove(chF)
		args = append(args, "-certfile", sm.path(chF))
	}
	pa, rel := sm.passinArg(passphrase)
	defer rel()
	args = append(args, pa...)
	out, se, err := sm.run(args, nil)
	if err != nil {
		return "", fmt.Errorf("OpenSSL sign: %s", cleanOpenSSLErr(se, err))
	}
	return pkcs7Payload(out)
}

// Encrypt creates a PKCS#7 enveloped-data payload (base64, no markers).
// Note: for smime -encrypt the recipient certificates are POSITIONAL
// arguments (-recip is only the decryption-side recipient).
func (sm *SMime) Encrypt(content []byte, certsPEM []string) (string, error) {
	inF, _ := writeTmp("smgo-smi-enc-in-*", content)
	defer os.Remove(inF)
	args := []string{"smime", "-encrypt", "-inform", "PEM", "-in", sm.path(inF),
		"-aes128", "-binary", "-outform", "PEM"}
	for i, pemStr := range certsPEM {
		cf, _ := writeTmp(fmt.Sprintf("smgo-smi-enc-cert%d-*", i), []byte(pemStr))
		defer os.Remove(cf)
		args = append(args, sm.path(cf))
	}
	out, se, err := sm.run(args, nil)
	if err != nil {
		return "", fmt.Errorf("OpenSSL encrypt: %s", cleanOpenSSLErr(se, err))
	}
	return pkcs7Payload(out)
}

// ExtractCertificates reads certs from a raw base64 PKCS7 body
// (PHP openssl_pkcs7_read of the wrapped sig part).
func (sm *SMime) ExtractCertificates(pkcs7Body string) []string {
	// Re-wrap the base64 at 64 chars: openssl's PEM reader rejects the
	// combination of a blank line after BEGIN and 76-char lines.
	raw := strings.TrimSpace(pkcs7Body)
	if der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(raw), "")); err == nil {
		lines := make([]string, 0, len(der)/48+2)
		b64 := base64.StdEncoding.EncodeToString(der)
		for i := 0; i < len(b64); i += 64 {
			e := i + 64
			if e > len(b64) {
				e = len(b64)
			}
			lines = append(lines, b64[i:e])
		}
		raw = strings.Join(lines, "\n")
	}
	wrapped := "-----BEGIN PKCS7-----\n\n" + raw + "\n-----END PKCS7-----\n"
	inF, _ := writeTmp("smgo-smi-p7-*", []byte(wrapped))
	defer os.Remove(inF)
	// NOTE: no "-noout" here — with pkcs7 -print_certs it suppresses the PEM
	// certificate output and leaves only the subject=/issuer= summary lines.
	out, _, err := sm.run([]string{"pkcs7", "-inform", "PEM", "-in", sm.path(inF),
		"-print_certs"}, nil)
	if err != nil {
		return nil
	}
	var res []string
	rest := []byte(out)
	for {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		res = append(res, string(pem.EncodeToMemory(blk)))
	}
	return res
}

// pkcs7Payload extracts the base64 between BEGIN/END PKCS7 markers.
func pkcs7Payload(pemOut string) (string, error) {
	blk, _ := pem.Decode([]byte(pemOut))
	if blk == nil || blk.Type != "PKCS7" {
		return "", fmt.Errorf("OpenSSL sign: failed to find p7s")
	}
	return base64.StdEncoding.EncodeToString(blk.Bytes), nil
}

func cleanOpenSSLErr(se string, err error) string {
	se = strings.TrimSpace(se)
	if se == "" {
		return err.Error()
	}
	return strings.Join(strings.Fields(se), " ")
}
