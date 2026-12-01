package doclang

import (
	"strings"
	"unicode"
)

// queryExtras are the question words, auxiliaries and elided clitics a
// question carries beside the function words of Detect's profiles. They
// say what is being asked, not what it is about, so a full-text leg that
// requires every token (or ranks by rarity) is better off without them.
var queryExtras = map[string]string{
	"en": "a an of in on at to by as it i you we my your what when where which who whom whose why how do does did can could should would will shall may might must any some tell me",
	"fr": "de la le l un une des du en au aux quel quelle quels quelles quoi quand comment pourquoi combien lequel laquelle lesquels lesquelles qu n s c j m t d l jusqu lorsqu puisqu a ai as avons avez t-il t-elle", //nolint:misspell // function words of the language
	"es": "de la el un lo al qué quién quiénes cuál cuáles cuándo dónde cómo cuánto cuántos cuántas se me te",                                                                                                          //nolint:misspell // function words of the language
	"de": "ein einer eines dem den was wer wann wo wie warum wieso welche welcher welches wieviel wurde wurden hat haben",                                                                                              //nolint:misspell // function words of the language
	"it": "di la il un lo gli cosa chi quando dove come perché quale quali quanto quanti l d un",                                                                                                                       //nolint:misspell // function words of the language
	"pt": "de a o um uma quem quando onde como porquê qual quais quanto quantos",                                                                                                                                       //nolint:misspell // function words of the language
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

func queryKey(tok string) string {
	return stripMarks(strings.ToLower(strings.Trim(tok, "'")))
}

// IsFunctionWord reports whether w is a function word of any supported
// language. It is for text with no language of its own to ask, such as
// the words of an entity label.
func IsFunctionWord(w string) bool {
	k := queryKey(w)
	for _, p := range queryProfiles {
		if _, ok := p.words[k]; ok {
			return true
		}
	}
	return false
}

// QueryContentWords returns the tokens of a query that say what it is
// about: the tokens that are not function words, question words or
// clitics of the query's language. The language is the one whose words
// the tokens hit most (a tie strips the words of every tied language);
// with no hit nothing is stripped. A query left with nothing keeps all
// its tokens. Tokens keep their case and order.
func QueryContentWords(query string) []string {
	var tokens []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}
	for _, r := range query {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '.' {
			cur.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	if len(tokens) == 0 {
		return nil
	}
	scores := make([]int, len(queryProfiles))
	best := 0
	for _, t := range tokens {
		k := queryKey(t)
		for i, p := range queryProfiles {
			if _, ok := p.words[k]; ok {
				scores[i]++
				best = max(best, scores[i])
			}
		}
	}
	if best == 0 {
		return tokens
	}
	var out []string
	for _, t := range tokens {
		k := queryKey(t)
		stop := false
		for i, p := range queryProfiles {
			if scores[i] != best {
				continue
			}
			if _, ok := p.words[k]; ok {
				stop = true
				break
			}
		}
		if !stop {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return tokens
	}
	return out
}
