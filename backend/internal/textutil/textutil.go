// Package textutil provides small, rune-safe string helpers shared by the
// service, ingestion and API layers.
package textutil

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// TruncateBytes cuts s to at most maxBytes bytes without splitting a UTF-8
// sequence (PostgreSQL rejects invalid UTF-8).
func TruncateBytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// TruncateWithEllipsis shortens s to at most maxBytes (rune-safe) and appends
// an ellipsis when anything was cut.
func TruncateWithEllipsis(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	return TruncateBytes(s, maxBytes) + "…"
}

// SanitizeLog keeps an attacker-supplied string on one line, replaces control
// characters and Unicode line separators, and truncates it rune-safely.
func SanitizeLog(v string, maxBytes int) string {
	v = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return '?'
		}
		return r
	}, v)
	if maxBytes <= 0 {
		return ""
	}
	if len(v) > maxBytes {
		return TruncateBytes(v, maxBytes) + "…"
	}
	return v
}
