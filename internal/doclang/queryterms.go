package doclang

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// queryExtras are the question words, auxiliaries and elided clitics a
// question carries beside the function words of Detect's profiles. They
// say what is being asked, not what it is about.
var queryExtras = map[string]string{
	"en": "a an if of in on at to by as it s i you we my your be do does did can could should would will shall may might must what when where which who whom whose why how any some tell me or our he she his her",
	"fr": "de la le l un une des du en au aux quel quelle quels quelles quoi quand comment pourquoi combien lequel laquelle lesquels lesquelles qu n s c j m t d jusqu lorsqu puisqu a ai as avons avez est-ce", //nolint:misspell // function words of the language
	"es": "de la el un lo al qué quién quiénes cuál cuáles cuándo dónde cómo cuánto cuántos cuántas se me te",                                                                                                   //nolint:misspell // function words of the language
	"de": "ein einer eines dem den was wer wann wo wie warum wieso welche welcher welches wieviel wurde wurden hat haben",                                                                                       //nolint:misspell // function words of the language
	"it": "di la il un lo gli cosa chi quando dove come perché quale quali quanto quanti l d un",                                                                                                                //nolint:misspell // function words of the language
	"pt": "de a o um uma quem quando onde como porquê qual quais quanto quantos",                                                                                                                                //nolint:misspell // function words of the language
	"ar": "ماذا متى أين كيف لماذا هل كم",
}

// unmistakableWords are grammar words that are no common content word,
// acronym or name in another supported language, so they are set aside
// without knowing the query's language: a short query has too few words to
// name one. Left out for that reason: die and den (English words), con, do,
// dos, os, pour, sur, au, aux, est, et, en (English words, OS, DoS), mit
// (MIT), di and dei (DI, DEI), dem, della, uma, ces (names and short
// forms). Capitals keep any of them as content (typedAsName).
var unmistakableWords = wordSet(
	// French, Spanish, Italian, Portuguese
	"de du des le la les un une dans avec cette quel quelle quels quelles " + //nolint:misspell // function words
		"el los las del una por que il gli das " +
		// German
		"der und ein eine für von ist " +
		// Arabic
		"في من على إلى عن أن إن")

// elisions are what French and Italian cut off before an apostrophe.
var elisions = wordSet("d l qu j n s c m t jusqu lorsqu puisqu dell nell dall sull")

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(words) {
		set[w] = true
	}
	return set
}

var queryProfiles = buildQueryProfiles()

func buildQueryProfiles() []profile {
	out := make([]profile, len(profiles))
	for i, p := range profiles {
		words := make(map[string]struct{}, len(p.words))
		for w := range p.words {
			words[w] = struct{}{}
		}
		for _, w := range strings.Fields(queryExtras[p.lang.Code]) {
			words[w] = struct{}{}
		}
		out[i] = profile{lang: p.lang, words: words}
	}
	return out
}

// queryWords splits a query on white space and drops the elided article
// before an apostrophe (l' in l'entrepôt). Any other apostrophe stays in its
// word: don't, O'Brien.
func queryWords(query string) []string {
	words := strings.Fields(query)
	out := make([]string, 0, len(words))
	for _, w := range words {
		if i := strings.IndexAny(w, "'’"); i > 0 && elisions[strings.ToLower(w[:i])] {
			_, size := utf8.DecodeRuneInString(w[i:])
			if rest := w[i+size:]; utf8.RuneCountInString(rest) > 1 {
				w = rest
			}
		}
		out = append(out, w)
	}
	return out
}

// wordTokens are the lower-cased letter and digit runs of one word.
func wordTokens(word string) []string {
	return strings.FieldsFunc(stripMarks(strings.ToLower(word)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// minLanguageHits is the fewest of its own function words that make a query
// read as a language other than English.
const minLanguageHits = 2

// queryProfile is the one language whose function words are stripped from a
// query: the one that clearly holds most of its words, English when none
// does. Pooling lists would strip AI (French) or MIT (German) from an
// English query. A German letter counts beside a German word, so die
// Kündigung reads as German and die casting does not.
func queryProfile(words []string) profile {
	english, best, bestHits, tied := profile{}, profile{}, 0, false
	englishHits := 0
	for _, p := range queryProfiles {
		hits := 0
		for _, w := range words {
			for _, tok := range wordTokens(w) {
				if _, ok := p.words[tok]; ok {
					hits++
				}
			}
		}
		if p.lang.Code == "de" && hits > 0 && englishHits == 0 &&
			slices.ContainsFunc(words, func(w string) bool { return strings.ContainsAny(strings.ToLower(w), "äöüß") }) {
			hits++
		}
		switch {
		case p.lang.Code == "en":
			english, englishHits = p, hits
		case hits > bestHits:
			best, bestHits, tied = p, hits, false
		case hits == bestHits:
			tied = true
		}
	}
	if tied || bestHits < minLanguageHits || bestHits <= englishHits {
		return english
	}
	return best
}

// bare is a word without the punctuation a sentence puts around it.
func bare(word string) string {
	return strings.Trim(word, "?!.,;:\"«»“”")
}

// typedAsName reports whether a word's capitals or brackets mark it as an
// acronym or a letter rather than grammar: IT, the D of vitamin D, (a). A
// capital I or A alone is the English word.
func typedAsName(word string) bool {
	text := bare(word)
	if len([]rune(text)) == 3 && strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
		return true
	}
	letters := []rune(strings.Trim(text, "()"))
	if len(letters) == 0 {
		return false
	}
	for _, r := range letters {
		if !unicode.IsUpper(r) {
			return false
		}
	}
	return len(letters) > 1 || (letters[0] != 'I' && letters[0] != 'A')
}

// ContentQuery returns query without the words that only carry grammar:
// the unmistakable ones of any language, and the function words, question
// words and clitics of the query's language (queryProfile). Acronyms and
// typed letters stay (typedAsName), and a word is dropped only when every
// part of it is grammar, so the parts of an identifier like 4.2(a) stay
// together. A query that would lose nothing is returned as typed; one made
// of grammar words alone has no content and returns "".
func ContentQuery(query string) string {
	words := queryWords(query)
	lang := queryProfile(words)
	grammar := func(word string) bool {
		if typedAsName(word) {
			return false
		}
		toks := wordTokens(word)
		return len(toks) > 0 && !slices.ContainsFunc(toks, func(t string) bool {
			_, ok := lang.words[t]
			return !ok && !unmistakableWords[t]
		})
	}
	out := make([]string, 0, len(words))
	content := false
	for _, w := range words {
		if grammar(w) {
			continue
		}
		content = content || len(wordTokens(w)) > 0
		out = append(out, w)
	}
	switch {
	case !content:
		return ""
	case slices.Equal(out, strings.Fields(query)):
		return query
	}
	return strings.Join(out, " ")
}
