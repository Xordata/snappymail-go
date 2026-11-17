package api

import (
	"bufio"
	"bytes"
	"testing"

	gtextproto "github.com/emersion/go-message/textproto"
)

// Self-contained regression fixtures for detectCryptoParts / markPgpChildSections
// (replaces the old scratch test that read volatile Z:\Temp dumps).

func detectFromRaw(t *testing.T, raw string) *cryptoParts {
	t.Helper()
	i := bytes.Index([]byte(raw), []byte("\r\n\r\n"))
	if i < 0 {
		t.Fatal("fixture has no header/body separator")
	}
	mh, err := gtextproto.ReadHeader(bufio.NewReader(bytes.NewReader([]byte(raw))))
	if err != nil {
		t.Fatalf("header: %v", err)
	}
	cp := &cryptoParts{}
	detectCryptoParts(buildCryptoTree(mh, bytes.NewReader([]byte(raw[i+4:])), ""), "", cp)
	return cp
}

const sigBoundary = `----=_NextPart_test_01`

func TestDetectSmimeSignedDetached(t *testing.T) {
	raw := `Content-Type: multipart/signed; micalg="sha-256";` + "\r\n" +
		` protocol="application/pkcs7-signature"; boundary="` + sigBoundary + `"` + "\r\n\r\n" +
		"--" + sigBoundary + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nhello\r\n" +
		"--" + sigBoundary + "\r\nContent-Type: application/pkcs7-signature; name=\"signature.p7s\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nQUJD\r\n" +
		"--" + sigBoundary + "--\r\n"
	cp := detectFromRaw(t, raw)
	if cp.smimeSigned == nil {
		t.Fatal("smimeSigned not detected")
	}
	if cp.smimeSigned["detached"] != true || cp.smimeSigned["sigPartId"] != "2" ||
		cp.smimeSigned["micAlg"] != "sha-256" || cp.smimeSigned["partId"] != "" {
		t.Errorf("bad smimeSigned: %v", cp.smimeSigned)
	}
}

func TestDetectSmimeOpaqueAndEncrypted(t *testing.T) {
	cp := detectFromRaw(t, "Content-Type: application/pkcs7-mime; smime-type=signed-data; name=\"smime.p7m\"\r\n"+
		"Content-Transfer-Encoding: base64\r\n\r\nQUJD\r\n")
	if cp.smimeSigned == nil || cp.smimeSigned["detached"] != false || cp.smimeSigned["partId"] != "" {
		t.Errorf("opaque signed not detected: %v", cp.smimeSigned)
	}
	cp = detectFromRaw(t, "Content-Type: application/pkcs7-mime; smime-type=enveloped-data; name=\"smime.p7m\"\r\n"+
		"Content-Transfer-Encoding: base64\r\n\r\nQUJD\r\n")
	if cp.smimeEncrypted == nil || cp.smimeEncrypted["partId"] != "" {
		t.Errorf("enveloped-data not detected: %v", cp.smimeEncrypted)
	}
}

func TestDetectPgpEncryptedRoot(t *testing.T) {
	b := "pgpbnd"
	raw := `Content-Type: multipart/encrypted; protocol="application/pgp-encrypted"; boundary="` + b + `"` + "\r\n\r\n" +
		"--" + b + "\r\nContent-Type: application/pgp-encrypted\r\n\r\nVersion: 1\r\n" +
		"--" + b + "\r\nContent-Type: application/octet-stream\r\n\r\nmsg\r\n" +
		"--" + b + "--\r\n"
	cp := detectFromRaw(t, raw)
	if cp.pgpEncrypted == nil || cp.pgpEncrypted["partId"] != "2" {
		t.Fatalf("pgpEncrypted not detected: %v", cp.pgpEncrypted)
	}
	set := map[string]bool{}
	markPgpChildSections(buildCryptoTree(mustHeader(t, raw), bytes.NewReader([]byte(raw[bytes.Index([]byte(raw), []byte("\r\n\r\n"))+4:])), ""), set)
	if !set["1"] || !set["2"] {
		t.Errorf("pgp child sections not marked: %v", set)
	}
}

func TestDetectPgpSignedNestedMicAlg(t *testing.T) {
	outer := "outerbnd"
	inner := "innerbnd"
	raw := "Content-Type: multipart/mixed; boundary=\"" + outer + "\"\r\n\r\n" +
		"--" + outer + "\r\nContent-Type: multipart/signed; micalg=\"pgp-sha256\";" +
		" protocol=\"application/pgp-signature\"; boundary=\"" + inner + "\"\r\n\r\n" +
		"--" + inner + "\r\nContent-Type: text/plain\r\n\r\nbody\r\n" +
		"--" + inner + "\r\nContent-Type: application/pgp-signature\r\n\r\nsig\r\n" +
		"--" + inner + "--\r\n" +
		"--" + outer + "\r\nContent-Type: text/plain; name=\"att.txt\"\r\n\r\natt\r\n" +
		"--" + outer + "--\r\n"
	cp := detectFromRaw(t, raw)
	if cp.pgpSigned == nil {
		t.Fatalf("pgpSigned not detected")
	}
	if cp.pgpSigned["partId"] != "1.1" || cp.pgpSigned["sigPartId"] != "1.2" ||
		cp.pgpSigned["micAlg"] != "pgp-sha256" {
		t.Errorf("bad nested pgpSigned: %v", cp.pgpSigned)
	}
}

func mustHeader(t *testing.T, raw string) gtextproto.Header {
	t.Helper()
	h, err := gtextproto.ReadHeader(bufio.NewReader(bytes.NewReader([]byte(raw))))
	if err != nil {
		t.Fatal(err)
	}
	return h
}
