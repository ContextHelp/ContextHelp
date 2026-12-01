// Package entitylabel holds the pure rules for the per-language labels
// of an entity (ADR-087 section 2): the match key of a label and the
// slug derived from a name written in a document.
package entitylabel

import (
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// foldAccents drops combining marks after decomposition: Latin accents
// and Arabic harakat alike. A transform.Chain holds buffers, so one is
// built per call: a shared one corrupts under concurrent callers (two
// requests normalising at once) and panics.
func foldAccents(s string) (string, error) {
	chain := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(chain, s)
	return out, err
}

// arabicFold maps the Arabic letters a spelling varies on to one form;
// -1 drops the rune (tatweel).
func arabicFold(r rune) rune {
	switch r {
	case 'ـ': // tatweel
		return -1
	case 'أ', 'إ', 'آ', 'ٱ': // alef with hamza, alef wasla
		return 'ا'
	}
	return r
}

// Norm is the match key of a label: NFKC, case-folded, accents and
// punctuation folded, whitespace collapsed, Arabic marks, tatweel and
// alef variants folded. Two labels with the same Norm name the same
// thing in the same namespace for the deterministic merge stage.
func Norm(s string) string {
	s = norm.NFKC.String(s)
	s = cases.Fold().String(s)
	s = strings.Map(arabicFold, s)
	// Accents fold after case folding: the fold of "ß" is "ss", not a mark.
	out, err := foldAccents(s)
	if err == nil {
		s = out
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			return r
		}
		return ' '
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// Fold is the exact-match key of a label: NFKC and whitespace collapsed,
// case and accents kept. Labels equal under Fold are an exact match;
// labels equal only under Norm are a folded one.
func Fold(s string) string {
	return strings.Join(strings.Fields(norm.NFKC.String(s)), " ")
}

// Slug derives an entity slug, "namespace/name", from the name as
// written: the name is folded as Norm folds it and its words joined by
// dashes. It returns "" when either part leaves nothing.
func Slug(namespace, name string) string {
	ns := strings.ToLower(strings.TrimSpace(namespace))
	words := strings.Fields(Norm(name))
	if ns == "" || len(words) == 0 {
		return ""
	}
	return ns + "/" + strings.Join(words, "-")
}
