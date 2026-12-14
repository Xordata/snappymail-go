package api

import "net"
import "testing"

// GHSA-m3v9-gh63-3jc8 backport: SecureFileName must be injective — the old
// single-dash scheme collided "alice+tag" and "alice-tag".
func TestSecureFileNameInjective(t *testing.T) {
	cases := map[string]string{
		"plain":            "plain",
		"test1@xor.world":  "test1@xor.world",
		"alice+tag":        "alice#2b-tag",
		"alice-tag":        "alice-tag",
		"a/b\\c":           "a#2f-b#5c-c",
		"we&ird+<>":        "we#26-ird#2b3c3e-",
	}
	for in, want := range cases {
		if got := secureFileName(in); got != want {
			t.Errorf("secureFileName(%q) = %q, want %q", in, got, want)
		}
	}
	if secureFileName("alice+tag") == secureFileName("alice-tag") {
		t.Fatal("collision: alice+tag and alice-tag map to the same name")
	}
}

// GHSA-c7cr-pr8h-mpp5 class: embedded-IPv4 forms must not bypass the guard.
func TestPublicUnicastIPEmbeddedForms(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1",
		"64:ff9b::10.0.0.5", "10.0.0.5", "169.254.169.254", "0.0.0.0",
	}
	allowed := []string{"8.8.8.8", "2606:4700:4700::1111", "64:ff9b::808:808"}
	for _, s := range blocked {
		if publicUnicastIP(net.ParseIP(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range allowed {
		if !publicUnicastIP(net.ParseIP(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}
