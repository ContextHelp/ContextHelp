// Package numnorm reads the numbers of a sentence in French and English
// notation and compares two sentences' numbers. The cross-language
// evaluation and the claim linker share it: a figure written "1 889" in
// one language and "1,889" in the other is the same number.
package numnorm

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// numberRe matches integers with thousands grouping and short decimals,
// in French ("1 889", "324,5") and English ("1,889", "324.5") notation.
var numberRe = regexp.MustCompile(`\d+(?:[ \x{00a0}\x{202f}.,]\d{3})*(?:[.,]\d{1,2})?`)

// ordinalRe matches an ordinal suffix right after a number: 3e, 1er,
// 2ème, 3ᵉ, 1st, 2nd, 3rd, 4th. Such numbers are written out in English
// ("third week"), so they are not counted.
var ordinalRe = regexp.MustCompile(`^(?:er|re|ère|e|è|ème|ᵉ|ʳᵉ|ᵉʳ|st|nd|rd|th)(?:[^\p{L}]|$)`)

// Numbers returns the distinct canonical number tokens of s (digits only),
// in order of appearance.
// Numbers glued to a letter (km2, CO2, H2O) and ordinals are skipped:
// units take exponent signs and ordinals become words in translation.
func Numbers(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, loc := range numberRe.FindAllStringIndex(s, -1) {
		if loc[0] > 0 {
			if r, _ := utf8.DecodeLastRuneInString(s[:loc[0]]); unicode.IsLetter(r) {
				continue
			}
		}
		if ordinalRe.MatchString(s[loc[1]:]) {
			continue
		}
		c := digitsOnly(s[loc[0]:loc[1]])
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Differ reports whether a and b state numbers that disagree: each holds
// a number the other lacks. A sentence that only adds a figure to the
// other's (a date, a detail) does not differ. It returns the numbers
// only a holds and only b holds, each sorted.
func Differ(a, b string) (differs bool, onlyA, onlyB []string) {
	na, nb := Numbers(a), Numbers(b)
	inB := map[string]bool{}
	for _, n := range nb {
		inB[n] = true
	}
	inA := map[string]bool{}
	for _, n := range na {
		inA[n] = true
		if !inB[n] {
			onlyA = append(onlyA, n)
		}
	}
	for _, n := range nb {
		if !inA[n] {
			onlyB = append(onlyB, n)
		}
	}
	sort.Strings(onlyA)
	sort.Strings(onlyB)
	return len(onlyA) > 0 && len(onlyB) > 0, onlyA, onlyB
}
