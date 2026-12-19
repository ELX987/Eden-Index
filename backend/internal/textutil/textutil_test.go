package textutil

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateBytesMultibyte(t *testing.T) {
	s := "Jita – 4·4 é"
	for n := 0; n <= len(s)+2; n++ {
		got := TruncateBytes(s, n)
		if len(got) > n || !utf8.ValidString(got) {
			t.Fatalf("TruncateBytes(%q, %d) = %q", s, n, got)
		}
		if !strings.HasPrefix(s, got) {
			t.Fatalf("TruncateBytes(%q, %d) = %q is not a prefix", s, n, got)
		}
	}
	if got := TruncateBytes("abcé", 4); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if got := TruncateBytes("abcé", 5); got != "abcé" {
		t.Fatalf("got %q", got)
	}
	if got := TruncateBytes("anything", 0); got != "" {
		t.Fatalf("zero limit = %q", got)
	}
}

func TestSanitizeLogInjectionAndMultibyte(t *testing.T) {
	in := "admin\nINFO forged\r\t\x00é–é" + strings.Repeat("é", 60)
	out := SanitizeLog(in, 40)
	if !utf8.ValidString(out) {
		t.Fatalf("invalid UTF-8: %q", out)
	}
	if strings.ContainsAny(out, "\n\r\t\x00") {
		t.Fatalf("control characters survived: %q", out)
	}
	if !strings.Contains(out, "?") {
		t.Fatalf("expected control characters to be replaced: %q", out)
	}
	if !strings.HasSuffix(out, "…") {
		t.Fatalf("expected ellipsis after truncation: %q", out)
	}
	if got := SanitizeLog("line1\u2028line2", 100); strings.Contains(got, "\u2028") {
		t.Fatalf("unicode line separator survived: %q", got)
	}
}
