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

// QueryWords splits a query into its words: on white space, and on the
// apostrophe of an elided clitic (l'entrepôt is l and entrepôt).
func QueryWords(query string) []string {
	return strings.FieldsFunc(query, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\'' || r == '’'
	})
}

// wordTokens are the lower-cased letter and digit runs of one word.
func wordTokens(word string) []string {
	return strings.FieldsFunc(stripMarks(strings.ToLower(word)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// ContentQuery returns query without the words that only carry grammar:
// function words, question words and clitics of the query's language. The
// language is the one whose words the query hits most (a tie strips the
// words of every tied language); with no hit nothing is stripped, and a
// query left with no letter or digit keeps all its words. A word is
// dropped only when every part of it is such a word, so the parts of an
// identifier like 4.2(a) stay together.
func ContentQuery(query string) string {
	words := QueryWords(query)
	scores := make([]int, len(queryProfiles))
	best := 0
	for _, w := range words {
		for _, tok := range wordTokens(w) {
			for i, p := range queryProfiles {
				if _, ok := p.words[tok]; ok {
					scores[i]++
					best = max(best, scores[i])
				}
			}
		}
	}
	if best == 0 {
		return query
	}
	function := func(tok string) bool {
		for i, p := range queryProfiles {
			if _, ok := p.words[tok]; ok && scores[i] == best {
				return true
			}
		}
		return false
	}
	var out []string
	content := false
	for _, w := range words {
		toks := wordTokens(w)
		if len(toks) > 0 && !slices.ContainsFunc(toks, func(t string) bool { return !function(t) }) {
			continue
		}
		content = content || len(toks) > 0
		out = append(out, w)
	}
	if !content {
		return query
	}
	return strings.Join(out, " ")
}
