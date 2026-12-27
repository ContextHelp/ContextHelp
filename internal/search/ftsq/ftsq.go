// Package ftsq holds the dialect-specific FTS query sanitizers and the
// tokenizer they share. It is a leaf package (stdlib only) so storage
// drivers can apply their own dialect's quoting at the driver boundary
// without importing the search compiler — the compiler and the drivers
// would otherwise form an import cycle through the driver factory.
//
// Both sanitizers reduce raw user text to the same token set; only the
// rendering differs per dialect. That keeps match semantics aligned across
// drivers: implicit AND over identical terms.
package ftsq

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PostgresRegconfig is the text-search configuration for the Postgres
// driver's generated tsvector column and every tsquery built against it.
// 'simple' is deliberate: no stemming and no stop-word removal, matching
// SQLite FTS5's default unicode61 tokenizer semantics so both drivers agree
// on what matches. This is the tokenizer-analog decision and feeds the FTS
// index signature.
const PostgresRegconfig = "simple"

// Tokenize splits s on non-alphanumeric boundaries (keeping '.'), the
// shared token rule for query decomposition, alias expansion, and both FTS
// sanitizers.
func Tokenize(s string) []string {
	var tokens []string
	var cur strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// ForSQLite converts free-text user input into a syntactically-safe SQLite
// FTS5 MATCH expression: each token becomes a quoted phrase (neutralizing
// every operator character inside), joined by FTS5's implicit AND. Raw user
// input previously reached MATCH directly, where FTS5 operators (-, :, ",
// *, AND, OR, NOT, NEAR, parens) acted as injection-style surface —
// `credit-eligible` errored with "no such column: eligible".
//
// Returns "" when the input has no usable tokens; callers treat that as
// match-nothing.
func ForSQLite(q string) string {
	tokens := Tokenize(q)
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, t := range tokens {
		// Embedded double-quotes are escaped per FTS5 spec by doubling
		// them. Tokenize already strips most punctuation but defend in
		// depth.
		escaped := strings.ReplaceAll(t, `"`, `""`)
		parts = append(parts, `"`+escaped+`"`)
	}
	return strings.Join(parts, " ")
}

// ForPostgres converts free-text user input into the text handed to
// websearch_to_tsquery. websearch neutralizes hostile syntax on its own,
// but raw hyphenated input ("credit-eligible") parses there as a strict
// `<->` phrase over compound-plus-part tokens, which text holding
// "credit eligible" does not satisfy — semantic drift from the SQLite leg.
// Space-joining the same token set ForSQLite quotes yields websearch's
// implicit AND over identical terms instead.
//
// Returns "" when the input has no usable tokens; callers treat that as
// match-nothing.
func ForPostgres(q string) string {
	tokens := Tokenize(q)
	for i, t := range tokens {
		// Bare, websearch reads "or" as its operator; quoted, as the word.
		if strings.EqualFold(t, "or") {
			tokens[i] = `"` + t + `"`
		}
	}
	return strings.Join(tokens, " ")
}

// words are the token groups of q's words, a word being a run without white
// space. Keeping one word's tokens together keeps a code (QX-7731-A,
// 4.2(b)) from matching another that shares parts of it.
func words(q string) [][]string {
	var out [][]string
	for _, w := range strings.Fields(q) {
		if t := Tokenize(w); len(t) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// ForSQLiteWords matches a document holding every word of q, or any one of
// them with anyWord, ranked by bm25. Each word is one quoted phrase: its
// tokens adjacent and in order, and operator words in the input stay text.
func ForSQLiteWords(q string, anyWord bool) string {
	groups := words(q)
	parts := make([]string, 0, len(groups))
	for _, w := range groups {
		parts = append(parts, `"`+strings.ReplaceAll(strings.Join(w, " "), `"`, `""`)+`"`)
	}
	if anyWord {
		return strings.Join(parts, " OR ")
	}
	return strings.Join(parts, " AND ")
}

// ForPostgresWords is ForSQLiteWords in websearch syntax. With anyWord, a
// code with a hyphen before a digit is also asked for as written: Postgres
// reads "-7001" in the stored text as one signed number, which the spaced
// tokens do not match.
func ForPostgresWords(q string, anyWord bool) string {
	var parts []string
	for _, field := range strings.Fields(q) {
		w := Tokenize(field)
		if len(w) == 0 {
			continue
		}
		parts = append(parts, `"`+strings.Join(w, " ")+`"`)
		if anyWord && signedNumber.MatchString(field) {
			parts = append(parts, `"`+strings.ReplaceAll(field, `"`, "")+`"`)
		}
	}
	if anyWord {
		return strings.Join(parts, " or ")
	}
	return strings.Join(parts, " ")
}

// How far "most words" goes: one word in four may be missing, never more
// than maxMissingWords, and of a longer query the maxMostWords longest words
// are read. Both keep the expression small: its cost on a large store grows
// with the number of phrases, here at most 660.
const (
	maxMissingWords = 2
	maxMostWords    = 12
)

// longestWords are q's distinct words, at most n of them: the longest, which
// tend to say the most, in the query's order.
func longestWords(q string, n int) [][]string {
	var groups [][]string
	seen := map[string]bool{}
	for _, g := range words(q) {
		if key := strings.ToLower(strings.Join(g, " ")); !seen[key] {
			seen[key] = true
			groups = append(groups, g)
		}
	}
	if len(groups) <= n {
		return groups
	}
	length := func(i int) int { return utf8.RuneCountInString(strings.Join(groups[i], " ")) }
	order := make([]int, len(groups))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return length(b) - length(a) })
	kept := order[:n]
	slices.Sort(kept)
	out := make([][]string, n)
	for i, at := range kept {
		out[i] = groups[at]
	}
	return out
}

// mostWords are the alternatives of "most of q's words": every choice of the
// words that may be missing, the others required.
func mostWords(q string) [][][]string {
	groups := longestWords(q, maxMostWords)
	n := len(groups)
	missing := min(n/4, maxMissingWords)
	switch {
	case n == 0:
		return nil
	case missing == 0:
		return [][][]string{groups}
	}
	var out [][][]string
	without := func(a, b int) {
		kept := make([][]string, 0, n-missing)
		for i, g := range groups {
			if i != a && i != b {
				kept = append(kept, g)
			}
		}
		out = append(out, kept)
	}
	for a := range n {
		if missing == 1 {
			without(a, a)
			continue
		}
		for b := a + 1; b < n; b++ {
			without(a, b)
		}
	}
	return out
}

// ForSQLiteMostWords matches a document holding three words of q in four,
// at most two missing, each word as ForSQLiteWords reads it. FTS5 binds AND
// tighter than OR, so no grouping is needed.
func ForSQLiteMostWords(q string) string {
	alternatives := mostWords(q)
	parts := make([]string, len(alternatives))
	for i, groups := range alternatives {
		phrases := make([]string, len(groups))
		for j, w := range groups {
			phrases[j] = `"` + strings.ReplaceAll(strings.Join(w, " "), `"`, `""`) + `"`
		}
		parts[i] = strings.Join(phrases, " AND ")
	}
	return strings.Join(parts, " OR ")
}

// ForPostgresMostWords is ForSQLiteMostWords in websearch syntax.
func ForPostgresMostWords(q string) string {
	alternatives := mostWords(q)
	parts := make([]string, len(alternatives))
	for i, groups := range alternatives {
		phrases := make([]string, len(groups))
		for j, w := range groups {
			phrases[j] = `"` + strings.Join(w, " ") + `"`
		}
		parts[i] = strings.Join(phrases, " ")
	}
	return strings.Join(parts, " or ")
}

// The shapes of a code or reference: a letter first and at least
// minCodeDigits digits (E4021, SUP-4411, QX-7731-A, v2.14.3), or a numbered
// clause with its letter (4.2(b)).
const minCodeDigits = 3

var signedNumber = regexp.MustCompile(`-\d`)

var clauseShape = regexp.MustCompile(`^\d+(\.\d+)*\([a-z]{1,2}\)$`)

// CodeWords are the words of q that have the shape of a code or reference,
// each once. A word with a digit is not one for that alone: ordinals,
// decimals, ratios, quantities, quarters, dates and amounts name no record.
func CodeWords(q string) []string {
	var out []string
	for _, w := range strings.Fields(q) {
		core := strings.TrimRight(strings.TrimLeftFunc(w, notLetterOrDigit), ".,;:!?\"'»”")
		if !clauseShape.MatchString(core) {
			core = strings.TrimRightFunc(core, notLetterOrDigit)
			first, _ := utf8.DecodeRuneInString(core)
			digits := 0
			for _, r := range core {
				if unicode.IsDigit(r) {
					digits++
				}
			}
			if !unicode.IsLetter(first) || digits < minCodeDigits {
				continue
			}
		}
		if !slices.Contains(out, core) {
			out = append(out, core)
		}
	}
	return out
}

func notLetterOrDigit(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }
