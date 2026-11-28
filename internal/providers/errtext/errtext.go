// Package errtext bounds provider error text: the part of a response kept
// in an error message, which ends up in logs and the upgrade status.
package errtext

import (
	"io"
	"strings"
	"unicode"
)

// Max is how many bytes of a response are kept in an error message.
const Max = 200

// Excerpt is the start of an error body, see Text.
func Excerpt(r io.Reader) string {
	b, _ := io.ReadAll(io.LimitReader(r, Max))
	return Text(string(b))
}

// Text is s cut to at most Max bytes, on one line: enough to tell "model
// not found" from a proxy page, not enough to echo content. A rune cut in
// half is dropped, control characters (escape sequences, NUL) become
// spaces.
func Text(s string) string {
	if len(s) > Max {
		s = s[:Max]
	}
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
