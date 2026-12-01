// Package taglabel is the one rule for tags a user types (hints, edited
// tags) and the one comparison for tag labels.
//
// Parse: commas and whitespace separate tags, in any mix and number;
// leading "#" signs on a tag are dropped; empty tags, and tags made only
// of ASCII punctuation (a lone "+" or "&"), are dropped. A tag therefore
// never holds a comma or a space nor starts with "#", so Parse is
// idempotent: a client may apply it before sending and the server again.
// Case is kept as typed.
//
// Key: labels compare case-insensitively by lower-casing
// (strings.ToLower: "Design" = "design", "Écriture" = "écriture"), the
// comparison the tagger steps have always used. The first spelling seen
// wins.
package taglabel

import (
	"strings"
	"unicode"
)

// Parse resolves user-typed tag values to tags: values concatenate in
// order, then each splits by the package rule. A tag equal under Key to
// an earlier one is dropped. Nil when nothing is left.
func Parse(vals []string) []string {
	var toks []string
	for _, v := range vals {
		for _, tok := range strings.FieldsFunc(v, isSeparator) {
			tok = strings.TrimLeft(tok, "#")
			if !punctOnly(tok) {
				toks = append(toks, tok)
			}
		}
	}
	return Dedupe(toks)
}

// Dedupe keeps the first of labels equal under Key, in order. Nil when
// labels is empty.
func Dedupe(labels []string) []string {
	var out []string
	seen := make(map[string]bool, len(labels))
	for _, l := range labels {
		if k := Key(l); !seen[k] {
			seen[k] = true
			out = append(out, l)
		}
	}
	return out
}

// Key is the comparison form of a label: two labels name the same tag
// when their Keys are equal. It is strings.ToLower, rune by rune, so a
// pair that lower-cases apart stays two tags (Greek final sigma "ς" and
// "σ"). It is a comparison key, never stored or shown.
func Key(label string) string { return strings.ToLower(label) }

func isSeparator(r rune) bool { return r == ',' || unicode.IsSpace(r) }

// punctOnly reports a token holding nothing but ASCII punctuation (or
// nothing at all): a stray separator such as "+" or "&", never a tag.
func punctOnly(tok string) bool {
	for _, r := range tok {
		if r > unicode.MaxASCII || !unicode.IsPunct(r) && !unicode.IsSymbol(r) {
			return false
		}
	}
	return true
}
