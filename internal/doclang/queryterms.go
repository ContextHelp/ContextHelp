package doclang

import (
	"slices"
	"strings"
	"unicode"
)

// queryExtras are the question words, auxiliaries and elided clitics a
// question carries beside the function words of Detect's profiles. They
// say what is being asked, not what it is about.
var queryExtras = map[string]string{
	"en": "a an if of in on at to by as it s i you we my your be do does did can could should would will shall may might must what when where which who whom whose why how any some tell me",
	"fr": "de la le l un une des du en au aux quel quelle quels quelles quoi quand comment pourquoi combien lequel laquelle lesquels lesquelles qu n s c j m t d jusqu lorsqu puisqu a ai as avons avez est-ce", //nolint:misspell // function words of the language
	"es": "de la el un lo al qué quién quiénes cuál cuáles cuándo dónde cómo cuánto cuántos cuántas se me te",                                                                                                   //nolint:misspell // function words of the language
	"de": "ein einer eines dem den was wer wann wo wie warum wieso welche welcher welches wieviel wurde wurden hat haben",                                                                                       //nolint:misspell // function words of the language
	"it": "di la il un lo gli cosa chi quando dove come perché quale quali quanto quanti l d un",                                                                                                                //nolint:misspell // function words of the language
	"pt": "de a o um uma quem quando onde como porquê qual quais quanto quantos",                                                                                                                                //nolint:misspell // function words of the language
	"ar": "ماذا متى أين كيف لماذا هل كم",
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

// queryWord is one word of a query. A clitic is what an apostrophe cuts off
// the front of the next word (l' in l'entrepôt).
type queryWord struct {
	text   string
	clitic bool
}

// queryWords splits a query on white space, and on the apostrophe of an
// elided clitic.
func queryWords(query string) []queryWord {
	var out []queryWord
	for _, field := range strings.Fields(query) {
		parts := strings.FieldsFunc(field, func(r rune) bool { return r == '\'' || r == '’' })
		for i, p := range parts {
			out = append(out, queryWord{text: p, clitic: i < len(parts)-1})
		}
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
// English query.
func queryProfile(words []queryWord) profile {
	english, best, bestHits, tied := profile{}, profile{}, 0, false
	englishHits := 0
	for _, p := range queryProfiles {
		hits := 0
		for _, w := range words {
			for _, tok := range wordTokens(w.text) {
				if _, ok := p.words[tok]; ok {
					hits++
				}
			}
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

// typedAsName reports whether a word's capitals or brackets mark it as an
// acronym or a letter rather than grammar: IT, the D of vitamin D, (a). A
// capital I or A alone is the English word.
func typedAsName(w queryWord) bool {
	text := strings.Trim(w.text, "?!.,;:\"«»“”")
	if len([]rune(text)) == 3 && strings.HasPrefix(text, "(") && strings.HasSuffix(text, ")") {
		return true
	}
	letters := []rune(strings.Trim(text, "()"))
	if len(letters) == 0 || w.clitic {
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
// function words, question words and clitics of the query's language
// (queryProfile). Acronyms and typed letters stay (typedAsName), and a word
// is dropped only when every part of it is grammar, so the parts of an
// identifier like 4.2(a) stay together. A query that would lose nothing, or
// every letter and digit, is returned as typed.
func ContentQuery(query string) string {
	words := queryWords(query)
	lang := queryProfile(words)
	function := func(tok string) bool {
		_, ok := lang.words[tok]
		return ok
	}
	var out []string
	content, dropped := false, false
	for _, w := range words {
		toks := wordTokens(w.text)
		if len(toks) > 0 && !typedAsName(w) && !slices.ContainsFunc(toks, func(t string) bool { return !function(t) }) {
			dropped = true
			continue
		}
		content = content || len(toks) > 0
		out = append(out, w.text)
	}
	if !dropped || !content {
		return query
	}
	return strings.Join(out, " ")
}
