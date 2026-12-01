package consolidation

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// shingleN is the length, in words, of a verbatim run that counts as a
// quoted passage.
const shingleN = 8

var (
	digitChain = regexp.MustCompile(`\b\d{1,3}(?:[\x{00a0}\x{202f}\x{2009} ,]\d{3})+\b`)
	dotChain   = regexp.MustCompile(`\b\d{1,3}(?:\.\d{3}){2,}\b`)
	decimalCom = regexp.MustCompile(`(\d),(\d{1,2})\b`)
	spaceRun   = regexp.MustCompile(`\s+`)
	wordRE     = regexp.MustCompile(`[\p{L}\p{N}]+`)

	foldChain = transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)

	punctRepl = strings.NewReplacer(
		" ", " ", " ", " ", " ", " ",
		"’", "'", "‘", "'", "ʼ", "'",
		"“", `"`, "”", `"`, "«", `"`, "»", `"`,
		"–", " ", "—", " ", "−", " ", "-", " ", "‑", " ",
		"œ", "oe", "æ", "ae", "ß", "ss",
	)
)

// Norm lowercases, strips accents, unifies quotes, spaces and hyphens,
// drops thousands separators inside digit runs and writes decimals with a
// point, so "1 436 354" and "1,436,354", "6,91" and "6.91" compare equal.
func Norm(s string) string {
	s = strings.ToLower(s)
	s = digitChain.ReplaceAllStringFunc(s, stripSeps)
	s = dotChain.ReplaceAllStringFunc(s, func(m string) string { return strings.ReplaceAll(m, ".", "") })
	s = decimalCom.ReplaceAllString(s, "$1.$2")
	s = punctRepl.Replace(s)
	if t, _, err := transform.String(foldChain, s); err == nil {
		s = t
	}
	return strings.TrimSpace(spaceRun.ReplaceAllString(s, " "))
}

func stripSeps(m string) string {
	var b strings.Builder
	for _, r := range m {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var anchorRE sync.Map // normalised anchor -> *regexp.Regexp

// HasAnchor reports whether the normalised text holds the anchor as a
// whole token run (a number is not found inside a longer number). An anchor
// may list alternatives separated by "|", one per language or spelling.
func HasAnchor(normText, anchor string) bool {
	for _, alt := range strings.Split(anchor, "|") {
		if hasOne(normText, alt) {
			return true
		}
	}
	return false
}

func hasOne(normText, anchor string) bool {
	a := Norm(anchor)
	if a == "" {
		return false
	}
	v, ok := anchorRE.Load(a)
	if !ok {
		re := regexp.MustCompile(`(?:^|[^\p{L}\p{N}.])` + regexp.QuoteMeta(a) + `(?:$|[^\p{L}\p{N}.]|\.(?:[^\p{N}]|$))`)
		v, _ = anchorRE.LoadOrStore(a, re)
	}
	re, _ := v.(*regexp.Regexp)
	return re != nil && re.MatchString(normText)
}

// HasAnchors reports whether every anchor occurs.
func HasAnchors(normText string, anchors []string) bool {
	for _, a := range anchors {
		if !HasAnchor(normText, a) {
			return false
		}
	}
	return len(anchors) > 0
}

// Sentences splits text at sentence ends and line breaks.
func Sentences(s string) []string {
	var out []string
	var cur []rune
	rs := []rune(s)
	flush := func() {
		if t := strings.TrimSpace(string(cur)); t != "" {
			out = append(out, t)
		}
		cur = cur[:0]
	}
	for i, r := range rs {
		if r == '\n' {
			flush()
			continue
		}
		cur = append(cur, r)
		if (r == '.' || r == '!' || r == '?') && (i+1 == len(rs) || unicode.IsSpace(rs[i+1])) {
			flush()
		}
	}
	flush()
	return out
}

// Sentence is the first sentence of body holding every anchor, or "".
func Sentence(body string, anchors []string) string {
	for _, s := range Sentences(body) {
		if HasAnchors(Norm(s), anchors) {
			return s
		}
	}
	return ""
}

// token is one word of a text with its folded form and position.
type token struct {
	raw        string
	fold       string
	line       int // index of the line the token sits on
	start, end int // byte range in the text
}

// tokenize splits text into words, folded per word, remembering the line.
func tokenize(s string) []token {
	out := make([]token, 0, 256)
	lineAt := func(pos int) int { return strings.Count(s[:pos], "\n") }
	for _, loc := range wordRE.FindAllStringIndex(s, -1) {
		w := s[loc[0]:loc[1]]
		f := strings.ToLower(w)
		if t, _, err := transform.String(foldChain, f); err == nil {
			f = t
		}
		f = strings.NewReplacer("œ", "oe", "æ", "ae").Replace(f)
		out = append(out, token{raw: w, fold: f, line: lineAt(loc[0]), start: loc[0], end: loc[1]})
	}
	return out
}

func shingles(toks []token) []string {
	if len(toks) == 0 {
		return nil
	}
	if len(toks) < shingleN {
		return []string{joinFold(toks)}
	}
	out := make([]string, 0, len(toks)-shingleN+1)
	for i := 0; i+shingleN <= len(toks); i++ {
		out = append(out, joinFold(toks[i:i+shingleN]))
	}
	return out
}

func joinFold(toks []token) string {
	parts := make([]string, len(toks))
	for i, t := range toks {
		parts[i] = t.fold
	}
	return strings.Join(parts, " ")
}

// Excerpt reduces a plain-text extract to at most max runes: section
// headings and blank lines dropped, cut on a line boundary when one falls
// in the second half.
func Excerpt(extract string, max int) string {
	var lines []string
	for _, ln := range strings.Split(extract, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || (len([]rune(ln)) < 40 && !strings.ContainsAny(ln, ".!?") && len(lines) > 0) {
			continue
		}
		lines = append(lines, ln)
	}
	s := strings.Join(lines, "\n")
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := string(r[:max])
	if i := strings.LastIndex(cut, "\n"); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut)
}
