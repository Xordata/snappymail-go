package imapx

import "testing"

func TestCheckIMAPText(t *testing.T) {
	ok := []string{"user", "test1@xor.world", "P\"a\\ss", "привет", "tab\tsep"}
	for _, s := range ok {
		if err := checkIMAPText("test", s); err != nil {
			t.Errorf("%q: ложный отказ: %v", s, err)
		}
	}
	bad := []string{"a\r\nb", "a\rb", "a\nb", "a\x00b", "\r\na9 NOOP"}
	for _, s := range bad {
		if err := checkIMAPText("test", s); err == nil {
			t.Errorf("%q: пропущен!", s)
		}
	}
}

func TestQuoteIMAPString(t *testing.T) {
	if got := quoteIMAPString(`a"b\c`); got != `"a\"b\\c"` {
		t.Errorf("quote: %s", got)
	}
}
