// Package doclang detects the natural language of a document so prompts
// can ask a model to answer in it.
//
// Detection counts function words (articles, prepositions, pronouns,
// auxiliaries) per language over the head of the text. It is
// deterministic, dependency-free and meant for prose of a few sentences or
// more; it names the languages below (English, French, Spanish, German,
// Italian, Arabic, Portuguese) and reports "unknown" for anything
// else, short input, or a near tie.
package doclang

import (
	"strings"
	"unicode"
)

// Language is a detected language: ISO 639-1 code and English name.
type Language struct {
	Code string
	Name string
}

// Unknown is the zero Language: nothing to assert.
var Unknown = Language{}

// Known reports whether the detection named a language.
func (l Language) Known() bool { return l.Code != "" }

const (
	// sampleBytes bounds the text scanned: the head of a document carries
	// its language.
	sampleBytes = 6000
	// minHits is the fewest function words the winner needs.
	minHits = 4
	// margin is how far the winner must lead the runner-up (winner >= margin x second).
	margin = 1.5
)

type profile struct {
	lang  Language
	words map[string]struct{}
}

func newProfile(code, name, words string) profile {
	m := map[string]struct{}{}
	for _, w := range strings.Fields(words) {
		m[w] = struct{}{}
	}
	return profile{lang: Language{Code: code, Name: name}, words: m}
}

// Words chosen to be frequent in their language and rare in the others
// (shared forms such as "a", "on", "son", "de", "me" are left out).
var profiles = []profile{
	newProfile("en", "English", "the and of to is are was were that this with for from have has had not but which their there would could should about into than then they been will can its"),
	newProfile("fr", "French", "le la les des du une est sont dans pour que qui sur pas avec ce cette ces au aux ont été être mais ou où comme plus par sont nous vous il elle ils elles leur leurs aussi très entre sans sous fait peut"),
	newProfile("es", "Spanish", "el los las del una es son en para que por con no se su sus como más pero fue ha han este esta estos estas también entre sobre muy hay está"),
	newProfile("de", "German", "der die das und ist sind nicht ein eine einer mit von zu für auf dem den des im auch werden wird wurde sich als bei nach über oder aber wie noch nur"),
	newProfile("it", "Italian", "il lo gli le di del della dei delle che è sono per con non una nel nella sono come più anche ma questo questa essere stato hanno cui"),
	newProfile("ar", "Arabic", "في من على إلى عن أن إن هذا هذه ذلك تلك التي الذي الذين كان كانت مع ما لا لم لن هو هي قد ثم أو كل بين عند بعد حتى منذ غير أي"),
	newProfile("pt", "Portuguese", "o os as do da dos das em um uma é são para que com não se por mais como mas foi tem têm este esta também entre sobre muito está"),
}

// Detect returns the language of text, or Unknown when the text is too
// short or ambiguous to tell.
func Detect(text string) Language {
	if len(text) > sampleBytes {
		text = text[:sampleBytes]
	}
	tokens := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		// Combining marks (Arabic harakat) stay inside the word.
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && r != '\''
	})
	scores := make([]int, len(profiles))
	for _, tok := range tokens {
		// Elided clitics: l'homme, d'un, qu'il, c'est count their stem.
		if i := strings.IndexByte(tok, '\''); i > 0 && i < len(tok)-1 {
			tok = tok[i+1:]
		}
		tok = strings.Trim(tok, "'")
		tok = stripMarks(tok)
		for i, p := range profiles {
			if _, ok := p.words[tok]; ok {
				scores[i]++
			}
		}
	}
	best, second := -1, -1
	for i, s := range scores {
		switch {
		case best < 0 || s > scores[best]:
			best, second = i, best
		case second < 0 || s > scores[second]:
			second = i
		}
	}
	if best < 0 || scores[best] < minHits {
		return Unknown
	}
	if second >= 0 && float64(scores[best]) < margin*float64(scores[second]) {
		return Unknown
	}
	return profiles[best].lang
}

// stripMarks drops combining marks so vocalized Arabic ("فِي") matches its
// plain form ("في"). Latin accents are precomposed in normal text and kept.
func stripMarks(tok string) string {
	if !strings.ContainsFunc(tok, unicode.IsMark) {
		return tok
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsMark(r) {
			return -1
		}
		return r
	}, tok)
}

// Instruction is the sentence that makes a model answer in the document's
// language, or "" when the language is unknown. noun names what is
// written ("summary", "tags").
func Instruction(l Language, noun string) string {
	if !l.Known() {
		return ""
	}
	return "Write the " + noun + " in " + l.Name + ", the language of the text."
}

// Codes lists the ISO 639-1 codes Detect can answer with.
func Codes() []string {
	out := make([]string, len(profiles))
	for i, p := range profiles {
		out[i] = p.lang.Code
	}
	return out
}
