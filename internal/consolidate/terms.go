package consolidate

import (
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
)

// termSet is the folded words a statement is matched against: the
// content words of the query and the words of the linked entities'
// labels, in every language, so a French question matches an English
// passage by the names in it.
type termSet map[string]struct{}

// newTermSet reads the content words of query and of the label strings.
func newTermSet(query string, labels []string) termSet {
	t := termSet{}
	for _, w := range doclang.QueryContentWords(query) {
		t.add(w)
	}
	for _, l := range labels {
		for _, w := range ftsq.Tokenize(l) {
			if !doclang.IsFunctionWord(w) {
				t.add(w)
			}
		}
	}
	return t
}

func (t termSet) add(w string) {
	k := entitylabel.Norm(w)
	if k == "" {
		return
	}
	if utf8.RuneCountInString(k) < 3 && !isNumber(k) {
		return
	}
	t[k] = struct{}{}
}

func isNumber(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// hits counts the distinct terms text holds.
func (t termSet) hits(text string) int {
	if len(t) == 0 {
		return 0
	}
	seen := map[string]struct{}{}
	for _, w := range strings.Fields(entitylabel.Norm(text)) {
		if _, ok := t[w]; ok {
			seen[w] = struct{}{}
		}
	}
	return len(seen)
}

// overlap maps hits to [0, 1): one hit is half, each further hit adds less.
func overlap(hits int) float64 {
	if hits <= 0 {
		return 0
	}
	return 1 - 1/float64(1+hits)
}
