package xlang

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// numberRe matches integers with thousands grouping and short decimals,
// in French ("1 889", "324,5") and English ("1,889", "324.5") notation.
var numberRe = regexp.MustCompile(`\d+(?:[ \x{00a0}\x{202f}.,]\d{3})*(?:[.,]\d{1,2})?`)

var wordRe = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}'’\-]*`)

// numberWords are the spelled forms a translator may use for small
// numbers; a digit token up to ten is also satisfied by its word.
var numberWords = map[string]string{
	"1": "one", "2": "two", "3": "three", "4": "four", "5": "five",
	"6": "six", "7": "seven", "8": "eight", "9": "nine", "10": "ten",
}

// exonyms map French place names to their usual English form, so a
// faithful translation is not counted as a name error.
var exonyms = map[string]string{
	"allemagne": "germany", "angleterre": "england", "espagne": "spain",
	"italie": "italy", "suisse": "switzerland", "belgique": "belgium",
	"pays-bas": "netherlands", "etats-unis": "united states",
	"royaume-uni": "united kingdom", "grece": "greece",
	"autriche": "austria", "russie": "russia", "chine": "china",
	"japon": "japan", "inde": "india", "pologne": "poland",
	"ecosse": "scotland", "pays": "country", "egypte": "egypt",
	"turquie": "turkey", "bretagne": "brittany", "corse": "corsica",
	"alpes": "alps", "londres": "london", "rome": "rome",
	"moscou": "moscow", "lisbonne": "lisbon", "vienne": "vienna",
	"anvers": "antwerp", "bruxelles": "brussels", "venise": "venice",
	"florence": "florence", "naples": "naples", "genes": "genoa",
	"constantinople": "constantinople", "jerusalem": "jerusalem",
	"majorque": "majorca", "quebec": "quebec", "angleterre,": "england",
	"pyrenees": "pyrenees", "rhin": "rhine", "danube": "danube",
	"tamise": "thames", "manche": "channel", "atlantique": "atlantic",
	"mediterranee": "mediterranean", "francais": "french",
	"francaise": "french", "france": "france", "paris": "paris",
}

// EntityReport counts what a translation kept of the original's numbers
// and capitalised names.
type EntityReport struct {
	Numbers, NumbersLost int
	Names, NamesLost     int
	LostNumbers          []string
	LostNames            []string
}

// ordinalRe matches an ordinal suffix right after a number: 3e, 1er,
// 2ème, 3ᵉ, 1st, 2nd, 3rd, 4th. Such numbers are written out in English
// ("third week"), so they are not counted.
var ordinalRe = regexp.MustCompile(`^(?:er|re|ère|e|è|ème|ᵉ|ʳᵉ|ᵉʳ|st|nd|rd|th)(?:[^\p{L}]|$)`)

// Numbers returns the distinct canonical number tokens of s (digits only).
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

// Names returns the distinct folded capitalised words of s that are
// neither sentence-initial nor seen in lower case elsewhere in s: proper
// nouns, not capitalised common words.
func Names(s string) []string {
	lower := map[string]bool{}
	locs := wordRe.FindAllStringIndex(s, -1)
	for _, l := range locs {
		w := s[l[0]:l[1]]
		if !startsUpper(w) {
			lower[Fold(w)] = true
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, l := range locs {
		w := strings.Trim(s[l[0]:l[1]], "-'’")
		if utf8.RuneCountInString(w) < 3 || !startsUpper(w) || sentenceInitial(s, l[0]) {
			continue
		}
		if allDigits(w) || isRoman(w) {
			continue
		}
		f := Fold(w)
		if lower[f] || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func startsUpper(w string) bool {
	r, _ := utf8.DecodeRuneInString(w)
	return unicode.IsUpper(r)
}

var romanRe = regexp.MustCompile(`^[IVXLCDM]+(?:er|e|ème|è)?$`)

// isRoman reports whether w is a Roman numeral with an optional ordinal
// suffix (XVIIe, Ier, XIV): centuries and regnal numbers, which
// translation renders as digits or words.
func isRoman(w string) bool { return romanRe.MatchString(w) }

func allDigits(w string) bool {
	for _, r := range w {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// sentenceInitial reports whether the word at byte offset i opens a
// sentence, line or quoted/parenthesised clause.
func sentenceInitial(s string, i int) bool {
	for j := i; j > 0; {
		r, sz := utf8.DecodeLastRuneInString(s[:j])
		j -= sz
		if unicode.IsSpace(r) {
			if r == '\n' {
				return true
			}
			continue
		}
		switch r {
		case '.', '!', '?', ':', '«', '"', '(', '—', '–':
			return true
		}
		return false
	}
	return true
}

// CheckEntities compares the numbers and proper names of orig with those
// kept in translated. A name counts as kept when its folded form, or its
// English exonym, occurs in the folded translation as a whole word.
func CheckEntities(orig, translated string) EntityReport {
	var r EntityReport
	tNums := map[string]bool{}
	for _, n := range Numbers(translated) {
		tNums[n] = true
	}
	tWords := " " + strings.Join(foldedWords(translated), " ") + " "
	for _, n := range Numbers(orig) {
		r.Numbers++
		if tNums[n] {
			continue
		}
		if w, ok := numberWords[n]; ok && strings.Contains(tWords, " "+w+" ") {
			continue
		}
		r.NumbersLost++
		r.LostNumbers = append(r.LostNumbers, n)
	}
	for _, n := range Names(orig) {
		r.Names++
		n = strings.ReplaceAll(n, "-", " ")
		if strings.Contains(tWords, " "+n+" ") {
			continue
		}
		if ex, ok := exonyms[n]; ok && strings.Contains(tWords, " "+ex+" ") {
			continue
		}
		r.NamesLost++
		r.LostNames = append(r.LostNames, n)
	}
	return r
}

func foldedWords(s string) []string {
	var out []string
	for _, w := range wordRe.FindAllString(s, -1) {
		f := strings.ReplaceAll(strings.Trim(Fold(w), "-'’"), "-", " ")
		out = append(out, f)
		if parts := strings.FieldsFunc(f, func(r rune) bool { return r == '-' || r == '\'' || r == '’' }); len(parts) > 1 {
			out = append(out, parts...)
		}
	}
	return out
}
