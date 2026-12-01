package numnorm

import (
	"math/big"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Kind says what a figure measures. Two figures of one kind can be two
// values of the same measurement, whatever the language they are written
// in; two figures of different kinds never are.
type Kind string

// The kinds of figure Figures reads.
const (
	KindMoney    Kind = "money"
	KindLength   Kind = "length"
	KindArea     Kind = "area"
	KindPower    Kind = "power"
	KindPercent  Kind = "percent"
	KindDuration Kind = "duration"
	// KindDate is a day, or a month and its year: "12 juin 2026",
	// "June 12, 2026", "mars 2026", "2026-06-12". A year alone is not a
	// date: it says too little about what it dates.
	KindDate Kind = "date"
)

// Figure is a measured figure or a date: Value is canonical, so the same
// figure written in French and in English notation, with or without a
// scale word ("4,2 millions d'euros", "4.2 million euros"), is equal.
type Figure struct {
	Kind  Kind
	Value string
}

// Count is a number counting a noun ("14 000 trains"): Noun is folded
// (lower case, no accents) and Value is canonical.
type Count struct {
	Noun, Value string
}

var foldChain = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

// Fold lower-cases s and removes its accents, so "Février" and "fevrier"
// compare equal.
func Fold(s string) string {
	s = strings.NewReplacer("œ", "oe", "Œ", "oe", "æ", "ae", "Æ", "ae", "’", "'").Replace(s)
	out, _, err := transform.String(foldChain, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

const monthNames = `january|february|march|april|may|june|july|august|september|october|november|december|` +
	`janvier|fevrier|mars|avril|mai|juin|juillet|aout|septembre|octobre|novembre|decembre` //nolint:misspell // French month

var monthNumber = map[string]string{
	"january": "01", "february": "02", "march": "03", "april": "04", "may": "05", "june": "06",
	"july": "07", "august": "08", "september": "09", "october": "10", "november": "11", "december": "12",
	"janvier": "01", "fevrier": "02", "mars": "03", "avril": "04", "mai": "05", "juin": "06",
	"juillet": "07", "aout": "08", "septembre": "09", "octobre": "10", "novembre": "11", "decembre": "12", //nolint:misspell // French month
}

// dateRe has four forms, tried at each position: ISO, day month year,
// month day year, month year. Capture groups of each form are read by
// dateValue.
var dateRe = regexp.MustCompile(`\b(?:` +
	`(\d{4})-(\d{2})(?:-(\d{2}))?` + // 1 2 3: iso
	`|(\d{1,2})(?:er|st|nd|rd|th)?\s+(` + monthNames + `)\s+(\d{4})` + // 4 5 6: day month year
	`|(` + monthNames + `)\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})` + // 7 8 9: month day year
	`|(` + monthNames + `)\s+(\d{4})` + // 10 11: month year
	`)\b`)

func dateValue(m []string) string {
	switch {
	case m[1] != "":
		v := m[1] + "-" + m[2]
		if m[3] != "" {
			v += "-" + m[3]
		}
		return v
	case m[4] != "":
		return m[6] + "-" + monthNumber[m[5]] + "-" + pad2(m[4])
	case m[7] != "":
		return m[9] + "-" + monthNumber[m[7]] + "-" + pad2(m[8])
	}
	return m[11] + "-" + monthNumber[m[10]]
}

func pad2(s string) string {
	if len(s) == 1 {
		return "0" + s
	}
	return s
}

// foldedOrdinalRe is ordinalRe on folded text.
var foldedOrdinalRe = regexp.MustCompile(`^(?:er|re|ere|e|eme|st|nd|rd|th)(?:[^a-z]|$)`)

var scaleRe = regexp.MustCompile(`^\s*(millions?|milliards?|billions?)\b`)

var scaleFactor = map[string]int64{"million": 1e6, "milliard": 1e9, "billion": 1e9}

// linkWordRe is what may stand between a count and its noun.
var linkWordRe = regexp.MustCompile(`^\s*(?:(?:de|des|du|d'|of|the|les|le|la|l')\s*)?([a-z]{4,})`)

type unitKind struct {
	kind Kind
	re   *regexp.Regexp
}

// units are tried in order after a number (and its scale word): area
// before length, since "m2" starts like "m".
var units = []unitKind{
	{KindArea, regexp.MustCompile(`^\s*(?:(?:m2|km2|sq\s*ft|sq\s*mi|hectares?|ha|acres?)\b|m²|km²)`)},
	{KindLength, regexp.MustCompile(`^\s*(?:km|cm|mm|m|metres?|meters?|kilometres?|kilometers?|ft|feet|foot|miles?|mi|yards?)\b`)}, //nolint:misspell // British spelling
	{KindPower, regexp.MustCompile(`^\s*(?:mw|gw|kw|tw|mwh|gwh|kwh|twh|megawatts?|gigawatts?|kilowatts?|watts?)\b`)},
	{KindPercent, regexp.MustCompile(`^\s*(?:%|(?:percent|per\s*cent|pour\s*cent|pourcents?)\b)`)},
	{KindMoney, regexp.MustCompile(`^\s*(?:(?:euros?|eur|usd|dollars?|gbp|pounds?|dinars?|dzd)\b|[€$£])`)},
	{KindDuration, regexp.MustCompile(`^\s*(?:ans?|annees?|years?|mois|months?|jours?|days?|semaines?|weeks?|heures?|hours?|minutes?|mins?|secondes?|seconds?)\b`)},
}

var (
	currencyBeforeRe = regexp.MustCompile(`[€$£]\s*$`)
	// elisionRe is the "d'" of "millions d'euros" and the "de" of "millions de visiteurs".
	elisionRe = regexp.MustCompile(`^(?:d'|de\s+|of\s+)`)
	numParts  = regexp.MustCompile(`^(\d+(?:[ \x{00a0}\x{202f}.,]\d{3})*)(?:[.,](\d{1,2}))?$`)
	sepRe     = regexp.MustCompile(`[ \x{00a0}\x{202f}.,]`)
)

// canonical writes a number token as plain decimal digits scaled by
// factor (0 or 1: not scaled).
func canonical(tok string, factor int64) string {
	m := numParts.FindStringSubmatch(tok)
	if m == nil {
		return digitsOnly(tok)
	}
	v := sepRe.ReplaceAllString(m[1], "")
	if m[2] != "" {
		v += "." + m[2]
	}
	r, ok := new(big.Rat).SetString(v)
	if !ok {
		return digitsOnly(tok)
	}
	if factor > 1 {
		r.Mul(r, new(big.Rat).SetInt64(factor))
	}
	if r.IsInt() {
		return r.Num().String()
	}
	return strings.TrimRight(r.FloatString(4), "0")
}

type located struct {
	pos int
	f   Figure
	c   *Count
}

// scan reads the dates and numbers of the folded text, in order.
func scan(s string) []located {
	t := Fold(s)
	var out []located
	masked := []byte(t)
	for _, loc := range dateRe.FindAllStringSubmatchIndex(t, -1) {
		m := make([]string, len(loc)/2)
		for i := range m {
			if loc[2*i] >= 0 {
				m[i] = t[loc[2*i]:loc[2*i+1]]
			}
		}
		out = append(out, located{pos: loc[0], f: Figure{KindDate, dateValue(m)}})
		for i := loc[0]; i < loc[1]; i++ {
			masked[i] = ' '
		}
	}
	t = string(masked)
	for _, loc := range numberRe.FindAllStringIndex(t, -1) {
		if r, _ := utf8.DecodeLastRuneInString(t[:loc[0]]); loc[0] > 0 && unicode.IsLetter(r) {
			continue
		}
		rest := t[loc[1]:]
		if foldedOrdinalRe.MatchString(rest) {
			continue
		}
		tok := t[loc[0]:loc[1]]
		factor := int64(1)
		if sm := scaleRe.FindStringSubmatch(rest); sm != nil {
			factor = scaleFactor[strings.TrimSuffix(sm[1], "s")]
			rest = rest[len(sm[0]):]
		}
		val := canonical(tok, factor)
		after := elisionRe.ReplaceAllString(strings.TrimLeft(rest, " "), "")
		if kind, ok := unitOf(after, rest, t[:loc[0]]); ok {
			out = append(out, located{pos: loc[0], f: Figure{kind, val}})
			continue
		}
		if factor == 1 && isYear(tok) {
			continue
		}
		if m := linkWordRe.FindStringSubmatch(after); len(m) > 1 && !isMonth(m[1]) {
			out = append(out, located{pos: loc[0], c: &Count{Noun: m[1], Value: val}})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].pos < out[j].pos })
	return out
}

func unitOf(after, rest, before string) (Kind, bool) {
	for _, u := range units {
		if u.re.MatchString(after) || u.re.MatchString(rest) {
			return u.kind, true
		}
	}
	if currencyBeforeRe.MatchString(before) {
		return KindMoney, true
	}
	return "", false
}

func isMonth(w string) bool { _, ok := monthNumber[w]; return ok }

// isYear reports a plain four-digit number from 1000 to 2100: a year,
// when no unit follows it.
func isYear(tok string) bool {
	if len(tok) != 4 || tok < "1000" || tok > "2100" {
		return false
	}
	return digitsOnly(tok) == tok
}

// Figures returns the distinct measured figures and dates of s, in order
// of appearance. A number with no unit, a year alone, an ordinal and a
// number glued to a letter (km2 aside) are not figures.
func Figures(s string) []Figure {
	var out []Figure
	seen := map[Figure]bool{}
	for _, l := range scan(s) {
		if l.c == nil && !seen[l.f] {
			seen[l.f] = true
			out = append(out, l.f)
		}
	}
	return out
}

// Counts returns the distinct numbers of s that count a noun, in order
// of appearance: "14 000 trains", "9 million visitors". Figures, dates
// and years are not counts. The noun is whatever word follows; the
// caller decides which nouns are worth comparing.
func Counts(s string) []Count {
	var out []Count
	seen := map[Count]bool{}
	for _, l := range scan(s) {
		if l.c != nil && !seen[*l.c] {
			seen[*l.c] = true
			out = append(out, *l.c)
		}
	}
	return out
}
