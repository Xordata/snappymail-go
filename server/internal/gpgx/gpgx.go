// Package gpgx wraps the gpg binary the way SnappyMail's SnappyMail\GPG\PGP
// (pure-PHP, inspired by PEAR Crypt_GPG) does: colon-parsed key listings,
// armored export/import, loopback pinentry for passphrases.
//
// PHP passes the passphrase through --command-fd/--status-fd pipes; Go cannot
// inherit fd 3+ on Windows, so we use --passphrase-file (temp file, removed
// after the run) with --pinentry-mode loopback — same effective behavior.
// Status lines are captured with --status-fd 1 where stdout is otherwise free
// (verify, import).
package gpgx

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const minVersion = "2.2.5"

// FindBinary locates the gpg executable (PHP GPG::findBinary parity plus an
// SMGO_GPG override for development machines).
func FindBinary() string {
	if p := os.Getenv("SMGO_GPG"); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("gpg"); err == nil {
		return p
	}
	for _, p := range []string{
		"/sw/bin/gpg", "/usr/bin/gpg", "/usr/local/bin/gpg",
		"/opt/local/bin/gpg", "/run/current-system/sw/bin/gpg",
		`C:\Program Files (x86)\GnuPG\bin\gpg.exe`,
		`C:\Program Files\GnuPG\bin\gpg.exe`,
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// GPG is one keyring bound to a homedir (PHP PGP instance).
type GPG struct {
	binary  string
	homedir string
	version string
	msys    bool // git-for-windows/MSYS gpg needs POSIX paths (/u/a/b)
}

// msysPath converts U:\a\b or U:/a/b to /u/a/b for MSYS-flavored gpg builds
// (git-for Windows ships gpg in <git>/usr/bin and treats "U:/x" as relative).
func msysPath(p string) string {
	p = filepath.ToSlash(p)
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) {
		return "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return p
}

// path renders a path for the gpg binary's flavor.
func (g *GPG) path(p string) string {
	if g.msys {
		return msysPath(p)
	}
	return filepath.ToSlash(p)
}

// New prepares a GnuPG instance for the homedir (created 0700).
// Returns (nil, nil) when no gpg binary is available (PHP GnuPG::getInstance
// returning null). Errors mirror PHP GnuPG()/Base constructor throws.
func New(homedir string) (*GPG, error) {
	bin := FindBinary()
	if bin == "" {
		return nil, nil
	}
	homedir = strings.TrimRight(homedir, `/\`)
	// PHP Base::__construct: BSD socket name limit
	if len(homedir)+len("/S.gpg-agent.extra") >= 104 {
		return nil, fmt.Errorf("socket name for S.gpg-agent.extra is too long")
	}
	if err := os.MkdirAll(homedir, 0o700); err != nil {
		return nil, fmt.Errorf("gpg homedir '%s' not writable", homedir)
	}
	g := &GPG{binary: bin, homedir: homedir, version: "2.0",
		msys: strings.Contains(strings.ToLower(filepath.ToSlash(bin)), "/usr/bin/")}
	// PHP constructor: gpg --with-colons --list-config
	out, err := g.raw("--with-colons", "--list-config")
	if err == nil {
		if m := regexp.MustCompile(`cfg:version:([0-9]+\.[0-9]+\.[0-9]+)`).FindStringSubmatch(out); m != nil {
			g.version = m[1]
		}
	}
	if versionLess(g.version, minVersion) {
		return nil, fmt.Errorf("gpg %s too old (need >= %s)", g.version, minVersion)
	}
	return g, nil
}

// Homedir exposes the keyring directory.
func (g *GPG) Homedir() string { return g.homedir }

func versionLess(a, b string) bool {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		an, bn := 0, 0
		if i < len(as) {
			an, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			bn, _ = strconv.Atoi(bs[i])
		}
		if an != bn {
			return an < bn
		}
	}
	return false
}

// execFiles runs gpg with stdin/stdout/stderr bound to TEMP FILES, not
// pipes: MSYS gpg spawns a detached gpg-agent that inherits pipe handles,
// which makes pipe-based capture block forever on Windows.
func execFiles(binary string, args []string, stdin []byte) (string, string, error) {
	inF, err := os.CreateTemp("", "smgo-gpg-in-*")
	if err != nil {
		return "", "", err
	}
	outF, err := os.CreateTemp("", "smgo-gpg-out-*")
	if err != nil {
		os.Remove(inF.Name())
		return "", "", err
	}
	errF, err := os.CreateTemp("", "smgo-gpg-err-*")
	if err != nil {
		os.Remove(inF.Name())
		os.Remove(outF.Name())
		return "", "", err
	}
	defer func() {
		os.Remove(inF.Name())
		os.Remove(outF.Name())
		os.Remove(errF.Name())
	}()
	if stdin != nil {
		_, _ = inF.Write(stdin)
	}
	inF.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	fi, _ := os.Open(inF.Name())
	defer fi.Close()
	fo, _ := os.OpenFile(outF.Name(), os.O_RDWR, 0o600)
	defer fo.Close()
	fe, _ := os.OpenFile(errF.Name(), os.O_RDWR, 0o600)
	defer fe.Close()
	cmd.Stdin, cmd.Stdout, cmd.Stderr = fi, fo, fe
	runErr := cmd.Run()
	so, _ := os.ReadFile(outF.Name())
	se, _ := os.ReadFile(errF.Name())
	return string(so), string(se), runErr
}

func (g *GPG) raw(args ...string) (string, error) {
	stdout, stderr, err := execFiles(g.binary, args, nil)
	if err != nil {
		msg := cleanStderr(stderr)
		if msg == "" {
			msg = err.Error()
		}
		return stdout, fmt.Errorf("%s", msg)
	}
	return stdout, nil
}

// common mirrors PHP PGP::exec default arguments (strict=false).
func (g *GPG) common(statusFD bool) []string {
	args := []string{
		// ToSlash: MSYS gpg.exe on Windows mangles backslash paths; native
		// POSIX gpg accepts forward slashes unchanged.
		"--homedir", g.path(g.homedir),
		"--no-secmem-warning",
		"--no-tty",
		"--no-default-keyring",
		"--no-options",
		"--no-permission-warning",
		"--exit-on-status-write-error",
		"--trust-model", "always",
	}
	if statusFD {
		args = append(args, "--status-fd", "1")
	}
	args = append(args, "--ignore-time-conflict", "--ignore-valid-from")
	return args
}

// run executes gpg with the common options; stdin feeds fd 0.
// When wantStatus is true, "[GNUPG:] " lines are extracted from stdout.
func (g *GPG) run(args []string, stdin []byte, wantStatus bool) (stdout string, status []string, err error) {
	full := append(g.common(wantStatus), args...)
	out, se, runErr := execFiles(g.binary, full, stdin)
	var st []string
	if wantStatus {
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "[GNUPG:] ") {
				st = append(st, line[len("[GNUPG:] "):])
			}
		}
	}
	if runErr != nil {
		// PHP parity: throw when exit code != 0 AND stderr produced any
		// lines (exec loop: `if ($throw && $exitCode && $errors) throw`).
		msg := cleanStderr(se)
		if msg == "" {
			msg = runErr.Error()
		}
		return out, st, fmt.Errorf("%s", msg)
	}
	return out, st, nil
}

var gpgPrefix = regexp.MustCompile(`(?m)^gpg(v|conf)?: `)

func cleanStderr(s string) string {
	lines := []string{}
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		l = strings.TrimSpace(gpgPrefix.ReplaceAllString(l, ""))
		if l != "" {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, ".\n")
}

// killAgent clears any cached passphrase (PHP Base::__destruct).
func (g *GPG) killAgent() {
	gc := filepath.Join(filepath.Dir(g.binary), "gpgconf")
	if _, err := os.Stat(gc); err != nil {
		if gc2, err2 := exec.LookPath("gpgconf"); err2 == nil {
			gc = gc2
		} else {
			return
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gc, "--homedir", g.path(g.homedir), "--kill", "gpg-agent")
	cmd.Env = append(os.Environ(), "GNUPGHOME="+g.homedir)
	_ = cmd.Run()
}

// Subkey is one key/subkey entry (PHP keyInfo subkeys element).
type Subkey = map[string]any

// ValidKeySpec reports whether s is safe to pass to gpg as a key
// specification (key id / fingerprint). Values arrive from client requests
// (keyId, signFingerprint, encryptFingerprints); anything starting with '-'
// would be parsed by gpg as an option (argument injection, e.g. --output).
// The UI only ever sends hex ids (optionally 0x-prefixed) from the key list.
func ValidKeySpec(s string) bool {
	s = strings.TrimPrefix(s, "0x")
	if len(s) < 6 || len(s) > 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// KeyInfo parses `gpg --with-colons --list-*` output exactly like PHP keyInfo.
func (g *GPG) KeyInfo(pattern string, private bool) ([]map[string]any, error) {
	if pattern != "" && !ValidKeySpec(pattern) {
		return nil, fmt.Errorf("invalid key specification")
	}
	args := []string{"--with-colons", "--with-fingerprint", "--fixed-list-mode"}
	if private {
		args = append(args, "--list-secret-keys")
	} else {
		args = append(args, "--list-public-keys")
	}
	if pattern != "" {
		args = append(args, "--utf8-strings", pattern)
	}
	out, _, err := g.run(args, nil, false)
	if err != nil {
		// PHP swallows "No public key" and returns an empty list
		if strings.Contains(err.Error(), "No public key") || strings.Contains(err.Error(), "No secret key") {
			return nil, nil
		}
		return nil, err
	}
	var keys []map[string]any
	var key map[string]any
	addSub := func(t []string) {
		sk := Subkey{
			"fingerprint":      "",
			"keyid":            field(t, 4),
			"timestamp":        field(t, 5),
			"expires":          field(t, 6),
			"is_secret":        t[0] == "ssb",
			"invalid":          false,
			"can_encrypt":      len(t) > 11 && strings.ContainsRune(t[11], 'e'),
			"can_sign":         len(t) > 11 && strings.ContainsRune(t[11], 's'),
			"can_certify":      len(t) > 11 && strings.ContainsRune(t[11], 'c'),
			"can_authenticate": len(t) > 11 && strings.ContainsRune(t[11], 'a'),
			"disabled":         false,
			"expired":          false,
			"revoked":          field(t, 1) == "r",
			"length":           field(t, 2),
			"algorithm":        field(t, 3),
		}
		key["subkeys"] = append(subs(key), sk)
	}
	for _, line := range strings.Split(out, "\n") {
		if line == "" {
			continue
		}
		t := strings.Split(line, ":")
		switch t[0] {
		case "pub", "sec":
			if key != nil {
				keys = append(keys, key)
			}
			key = map[string]any{
				"disabled":    false,
				"expired":     false,
				"revoked":     false,
				"is_secret":   false, // PHP: 'ssb' === tokens[0] — always false here
				"can_sign":    len(t) > 11 && strings.ContainsRune(t[11], 's'),
				"can_encrypt": len(t) > 11 && strings.ContainsRune(t[11], 'e'),
				"uids":        []any{},
				"subkeys":     []any{},
			}
			addSub(t) // PHP fall-through
		case "sub", "ssb":
			if key == nil {
				continue
			}
			addSub(t)
		case "fpr":
			if key == nil {
				continue
			}
			s := subs(key)
			if len(s) > 0 {
				s[len(s)-1]["fingerprint"] = field(t, 9)
			}
		case "grp":
			if key == nil {
				continue
			}
			s := subs(key)
			if len(s) > 0 {
				s[len(s)-1]["keygrip"] = field(t, 9)
			}
		case "uid":
			if key == nil {
				continue
			}
			key["uids"] = append(uids(key), parseUID(field(t, 9), field(t, 1) == "r"))
		}
	}
	if key != nil {
		keys = append(keys, key)
	}
	return keys, nil
}

func field(t []string, i int) string {
	if i < len(t) {
		return t[i]
	}
	return ""
}

func subs(k map[string]any) []Subkey {
	s, _ := k["subkeys"].([]Subkey)
	return s
}

func uids(k map[string]any) []any {
	s, _ := k["uids"].([]any)
	return s
}

var (
	reUIDEmail    = regexp.MustCompile(`^(.*?)<([^>]+)>$`)
	reUIDComment  = regexp.MustCompile(`^(.+?) \(([^)]+)\)$`)
	reUIDBareMail = regexp.MustCompile(`^\S+@\S+$`)
)

// stripcslashes mirrors PHP stripcslashes (gpg colon output escapes).
func stripcslashes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte(0x0b)
		case 'f':
			b.WriteByte(0x0c)
		case 'b':
			b.WriteByte(0x08)
		case 'a':
			b.WriteByte(0x07)
		case '\\', '\'', '"', '?':
			b.WriteByte(s[i])
		case 'x':
			if i+2 < len(s) {
				if n, err := strconv.ParseUint(s[i+1:i+3], 16, 8); err == nil {
					b.WriteByte(byte(n))
					i += 2
					continue
				}
			}
			b.WriteByte('\\')
			b.WriteByte('x')
		default:
			// octal
			if s[i] >= '0' && s[i] <= '7' {
				oct := string(s[i])
				for len(oct) < 3 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '7' {
					i++
					oct += string(s[i])
				}
				if n, err := strconv.ParseUint(oct, 8, 16); err == nil && n <= 255 {
					b.WriteByte(byte(n))
					continue
				}
			}
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func parseUID(raw string, revoked bool) map[string]any {
	s := stripcslashes(raw)
	name, email, comment := "", "", ""
	if m := reUIDEmail.FindStringSubmatch(s); m != nil {
		s = strings.TrimSpace(m[1])
		email = m[2]
	}
	if m := reUIDComment.FindStringSubmatch(s); m != nil {
		s = m[1]
		comment = m[2]
	}
	if email == "" && reUIDBareMail.MatchString(s) {
		email = s
	} else {
		name = s
	}
	return map[string]any{
		"name":    name,
		"comment": comment,
		"email":   email,
		"uid":     raw,
		"revoked": revoked,
		"invalid": false,
	}
}

// AllKeysInfo mirrors PHP allKeysInfo: public keys expose can_verify instead
// of can_sign; private keys expose can_decrypt instead of can_encrypt.
func (g *GPG) AllKeysInfo() (map[string]any, error) {
	res := map[string]any{"public": []any{}, "private": []any{}}
	pub, err := g.KeyInfo("", false)
	if err != nil {
		return nil, err
	}
	for _, k := range pub {
		k["can_verify"] = k["can_sign"]
		delete(k, "can_sign")
		res["public"] = append(res["public"].([]any), k)
	}
	priv, err := g.KeyInfo("", true)
	if err != nil {
		return nil, err
	}
	for _, k := range priv {
		k["can_decrypt"] = k["can_encrypt"]
		delete(k, "can_encrypt")
		res["private"] = append(res["private"].([]any), k)
	}
	return res, nil
}

func firstFingerprint(keys []map[string]any) string {
	if len(keys) == 0 {
		return ""
	}
	s := subs(keys[0])
	if len(s) == 0 {
		return ""
	}
	if f, _ := s[0]["fingerprint"].(string); f != "" {
		return f
	}
	k, _ := s[0]["keyid"].(string)
	return k
}

// Export armored-exports a key (PHP PGP::export). isPrivate with passphrase
// uses loopback pinentry via a temp passphrase file.
func (g *GPG) Export(fingerprint, passphrase string, isPrivate bool) (string, error) {
	keys, err := g.KeyInfo(fingerprint, isPrivate)
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		what := "Public"
		if isPrivate {
			what = "Private"
		}
		return "", fmt.Errorf("%s key not found: %s", what, fingerprint)
	}
	fpr := firstFingerprint(keys)
	// NOTE: all options must precede the positional key spec — gpg ignores
	// options after it ("not considered an option").
	args := []string{"--export", "--armor"}
	if isPrivate {
		args = []string{"--export-secret-keys", "--armor"}
	}
	pf, err := writePassFile(passphrase)
	if err != nil {
		return "", err
	}
	defer os.Remove(pf)
	if isPrivate {
		args = append(args, "--pinentry-mode", "loopback", "--passphrase-file", g.path(pf))
	}
	args = append(args, fpr)
	out, _, err := g.run(args, nil, false)
	if isPrivate {
		g.killAgent()
	}
	if err != nil {
		return "", err
	}
	return out, nil
}

func writePassFile(pass string) (string, error) {
	f, err := os.CreateTemp("", "smgo-pass-*")
	if err != nil {
		return "", err
	}
	_, werr := f.WriteString(pass)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("passphrase file")
	}
	return f.Name(), nil
}

// Import imports an armored/binary key (PHP PGP::import). Returns the
// IMPORT_RES stats map, or nil when gpg reported no result.
func (g *GPG) Import(keydata string) (map[string]any, error) {
	if keydata == "" {
		return nil, fmt.Errorf("No valid input data found.")
	}
	out, st, err := g.run([]string{"--import", "--batch"}, []byte(keydata), true)
	_ = out
	if err != nil {
		return nil, err
	}
	for _, line := range st {
		if strings.HasPrefix(line, "IMPORT_RES ") {
			t := strings.Split(strings.TrimPrefix(line, "IMPORT_RES "), " ")
			num := func(i int) int {
				if i < len(t) {
					n, _ := strconv.Atoi(t[i])
					return n
				}
				return 0
			}
			return map[string]any{
				"imported":        num(2),
				"unchanged":       num(4),
				"newuserids":      num(5),
				"newsubkeys":      num(6),
				"secretimported":  num(10),
				"secretunchanged": num(11),
				"newsignatures":   num(7),
				"skippedkeys":     num(12),
				"fingerprint":     "",
			}, nil
		}
	}
	return nil, nil
}

// DeleteKey removes a key by id/fingerprint (PHP PGP::deleteKey).
func (g *GPG) DeleteKey(keyID string, private bool) error {
	keys, err := g.KeyInfo(keyID, private)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		what := "Public"
		if private {
			what = "Private"
		}
		return fmt.Errorf("%s key not found: %s", what, keyID)
	}
	fpr := firstFingerprint(keys)
	what := "--delete-key"
	if private {
		what = "--delete-secret-key"
	}
	_, _, err = g.run([]string{"--batch", "--yes", what, fpr}, nil, false)
	return err
}

// Decrypt decrypts armored PGP data with the passphrase (loopback).
func (g *GPG) Decrypt(armored []byte, passphrase string) (string, error) {
	pf, err := writePassFile(passphrase)
	if err != nil {
		return "", err
	}
	defer os.Remove(pf)
	args := []string{"--decrypt", "--skip-verify",
		"--pinentry-mode", "loopback", "--passphrase-file", g.path(pf)}
	out, _, err := g.run(args, armored, false)
	g.killAgent()
	if err != nil {
		return "", err
	}
	return out, nil
}

// SignDetached produces an armored detached signature (PHP _sign with
// SIG_MODE_DETACH + armor).
func (g *GPG) SignDetached(data []byte, keyID, passphrase string) (string, error) {
	if !ValidKeySpec(keyID) {
		return "", fmt.Errorf("invalid key specification")
	}
	pf, err := writePassFile(passphrase)
	if err != nil {
		return "", err
	}
	defer os.Remove(pf)
	args := []string{"--detach-sign", "--armor", "--local-user", keyID,
		"--pinentry-mode", "loopback", "--passphrase-file", g.path(pf)}
	out, _, err := g.run(args, data, false)
	g.killAgent()
	if err != nil {
		return "", err
	}
	return out, nil
}

// Encrypt encrypts to the given key fingerprints (PHP _encrypt).
func (g *GPG) Encrypt(data []byte, keyIDs []string) (string, error) {
	for _, id := range keyIDs {
		if !ValidKeySpec(id) {
			return "", fmt.Errorf("invalid key specification")
		}
	}
	args := []string{"--encrypt", "--armor"}
	for _, id := range keyIDs {
		args = append(args, "--recipient", id)
	}
	out, _, err := g.run(args, data, false)
	if err != nil {
		return "", err
	}
	return out, nil
}

// EncryptedMessageKeys returns ENC_TO key ids of an armored message
// (PHP getEncryptedMessageKeys).
func (g *GPG) EncryptedMessageKeys(armored string) []string {
	outF, err := writeTemp("smgo-gpg-devnull-*", nil)
	if err != nil {
		return nil
	}
	defer os.Remove(outF)
	// plaintext discarded to a file so --status-fd 1 stays clean
	args := []string{"--decrypt", "--skip-verify", "--output", g.path(outF)}
	_, st, _ := g.run(args, []byte(armored), true)
	var ids []string
	for _, line := range st {
		t := strings.Split(line, " ")
		if len(t) > 1 && t[0] == "ENC_TO" {
			ids = append(ids, t[1])
		}
	}
	return ids
}

var rePercent = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

func statusURLDecode(s string) string {
	// PHP rawurldecode: %XX and + — gpg status percent-encodes the uid
	if !rePercent.MatchString(s) && !strings.Contains(s, "+") {
		return s
	}
	v, err := url.QueryUnescape(s)
	if err != nil {
		return s
	}
	return v
}

// Verify verifies signed text (signature == "" → the text itself is signed /
// clearsigned; otherwise detached). Returns PHP _verify-shaped entries.
func (g *GPG) Verify(text, signature string) ([]map[string]any, error) {
	var args []string
	var stdin []byte
	var dataFile, sigFile string
	if signature != "" {
		var err error
		dataFile, err = writeTemp("smgo-verify-data-*", []byte(text))
		if err != nil {
			return nil, err
		}
		sigFile, err = writeTemp("smgo-verify-sig-*", []byte(signature))
		if err != nil {
			os.Remove(dataFile)
			return nil, err
		}
		defer os.Remove(dataFile)
		defer os.Remove(sigFile)
		args = []string{"--verify", g.path(sigFile), g.path(dataFile)}
	} else {
		args = []string{"--verify"}
		stdin = []byte(text)
	}
	_, st, err := g.run(args, stdin, true)
	if err != nil {
		return nil, err
	}
	sigs := []map[string]any{}
	for _, line := range st {
		t := strings.Split(line, " ")
		switch t[0] {
		case "VERIFICATION_COMPLIANCE_MODE", "TRUST_FULLY":
		case "EXPSIG", "EXPKEYSIG", "REVKEYSIG", "BADSIG", "ERRSIG", "GOODSIG":
			good := t[0] == "GOODSIG"
			uid := ""
			if len(t) > 2 {
				uid = statusURLDecode(strings.Join(t[2:], " "))
			}
			keyid := ""
			if len(t) > 1 {
				keyid = t[1]
			}
			sigs = append(sigs, map[string]any{
				"fingerprint": "",
				"validity":    0,
				"timestamp":   0,
				"status":      b2i(!good),
				"summary":     map[bool]int{true: 0, false: 4}[good],
				"keyid":       keyid,
				"uid":         uid,
				"valid":       false,
			})
		case "VALIDSIG":
			if len(sigs) > 0 {
				last := sigs[len(sigs)-1]
				if len(t) > 1 {
					last["fingerprint"] = t[1]
				}
				num := func(i int) int {
					if i < len(t) {
						n, _ := strconv.Atoi(t[i])
						return n
					}
					return 0
				}
				last["timestamp"] = num(3)
				last["expires"] = num(4)
				last["version"] = num(5)
				last["valid"] = 0
			}
		}
	}
	return sigs, nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func writeTemp(pattern string, data []byte) (string, error) {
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
