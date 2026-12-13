package service

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Where a phrase occurs weighs differently: a title names the subject,
// a URL only hints at it.
const (
	weightTitle   = 3.0
	weightContent = 1.0
	weightURL     = 1.0
)

// maxPhraseWords is the longest phrase (in words) matched against text.
const maxPhraseWords = 6

// suggestStopWords are single words never matched from text: they would
// match nearly every page.
var suggestStopWords = map[string]bool{
	"the": true, "and": true, "or": true, "but": true, "in": true, "on": true,
	"at": true, "to": true, "for": true, "of": true, "with": true, "by": true,
	"from": true, "is": true, "are": true, "was": true, "were": true, "be": true,
	"it": true, "its": true, "this": true, "that": true, "an": true, "as": true,
	"if": true, "so": true, "no": true, "not": true, "we": true, "you": true,
	"he": true, "she": true, "they": true, "my": true, "our": true, "your": true,
	"http": true, "https": true, "www": true, "com": true, "html": true,
}

// evidence is the weighted word n-grams of a draft: each run of 1 to
// maxPhraseWords consecutive words, joined by a space, with the summed
// weight of its occurrences.
type evidence map[string]float64

// newEvidence reads title, content (its first maxBytes) and the URL's
// host and path words.
func newEvidence(title, content, rawURL string, maxBytes int) evidence {
	if len(content) > maxBytes {
		content = strings.ToValidUTF8(content[:maxBytes], "")
	}
	ev := evidence{}
	ev.add(title, weightTitle)
	ev.add(content, weightContent)
	ev.add(urlWords(rawURL), weightURL)
	return ev
}

func (ev evidence) add(text string, w float64) {
	words := phraseWords(text)
	for i := range words {
		key := ""
		for n := 0; n < maxPhraseWords && i+n < len(words); n++ {
			if n == 0 {
				key = words[i]
			} else {
				key += " " + words[i+n]
			}
			ev[key] += w
		}
	}
}

// weight is the evidence for phrase, a label as typed; 0 when the
// phrase is unmatchable (empty, too long, a lone stop word or one
// character) or absent.
func (ev evidence) weight(phrase string) float64 {
	key := phraseKey(phrase)
	if key == "" {
		return 0
	}
	return ev[key]
}

// phraseKey is the form a phrase is matched in: its words (as
// phraseWords reads them from the label's match key) joined by a space,
// or "" when it cannot be matched from text.
func phraseKey(phrase string) string {
	words := phraseWords(taglabel.MatchKey(phrase))
	switch {
	case len(words) == 0 || len(words) > maxPhraseWords:
		return ""
	case len(words) == 1 && (suggestStopWords[words[0]] || utf8.RuneCountInString(words[0]) < 2):
		return ""
	}
	return strings.Join(words, " ")
}

// phraseWords lower-cases text and splits it into words: runs of
// letters, digits, "+" and "#" (so "c++" and "c#" stay words). Every
// other character separates, joiners included, so "machine-learning"
// and "Machine Learning" read alike.
func phraseWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '+' && r != '#'
	})
}

// urlWords is the host (without "www." and the top-level label) and the
// path of rawURL as text; "" when it does not parse.
func urlWords(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	if i := strings.LastIndexByte(host, '.'); i > 0 {
		host = host[:i]
	}
	return host + " " + u.Path
}
