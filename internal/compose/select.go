package compose

import (
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// How a structure was chosen (Selection.Basis).
const (
	BasisExplicit = "explicit"
	BasisLexicon  = "lexicon"
	BasisShape    = "set_shape"
	BasisDefault  = "default"
)

// maxShortQuestionWords bounds a "single short factual question".
const maxShortQuestionWords = 20

// Selection is the structure chosen for a request and why.
type Selection struct {
	Structure string `json:"structure"`
	// Basis is explicit, lexicon, set_shape or default.
	Basis string `json:"basis"`
	// Detail names the marker or the shape that decided: "fr:chronolog*",
	// "two entities of place".
	Detail string `json:"detail,omitempty"`
}

// lexiconOrder is the order the lexicons are asked in when a query holds
// markers of several intents: the narrower intent wins ("compare the
// disagreements" is a conflicts request).
var lexiconOrder = []string{Conflicts, Comparison, Changes, Timeline, Decisions, FAQ, Brief}

// Select picks the structure. An explicit structure wins. Otherwise the
// query is read against the lexicons of every supported language, then the
// shape of the set decides: two or more entities of one namespace that the
// query names suggest a comparison, a short factual question an answer,
// anything else a brief. No model is asked: the choice is the same on every
// run.
func Select(query, explicit string, set *consolidate.KnowledgeSet) Selection {
	if explicit != "" {
		return Selection{Structure: explicit, Basis: BasisExplicit}
	}
	tokens := strings.Fields(entitylabel.Norm(query))
	codes := doclang.Codes()
	// The language of the query goes first, so a marker that two
	// languages share is read in the query's own.
	if l := doclang.Detect(query); l.Known() {
		codes = append([]string{l.Code}, slices.DeleteFunc(slices.Clone(codes), func(c string) bool { return c == l.Code })...)
	}
	for _, name := range lexiconOrder {
		for _, code := range codes {
			for _, m := range compiled[code].byStructure[name] {
				if m.matches(tokens) {
					return Selection{Structure: name, Basis: BasisLexicon, Detail: code + ":" + m.raw}
				}
			}
		}
	}
	if set != nil {
		if ns, ok := sameNamespacePair(set); ok {
			return Selection{Structure: Comparison, Basis: BasisShape, Detail: "two entities of " + ns}
		}
	}
	if shortQuestion(query, tokens, codes) {
		return Selection{Structure: Answer, Basis: BasisShape, Detail: "short factual question"}
	}
	return Selection{Structure: Brief, Basis: BasisDefault}
}

// sameNamespacePair reports whether the query names two or more entities of
// one namespace, and which.
func sameNamespacePair(set *consolidate.KnowledgeSet) (string, bool) {
	count := map[string]int{}
	for _, e := range set.Entities {
		if !e.Linked {
			continue
		}
		if ns := namespaceOf(e.Slug); ns != "" {
			count[ns]++
		}
	}
	best, n := "", 0
	for ns, c := range count {
		if c > n || (c == n && ns < best) {
			best, n = ns, c
		}
	}
	return best, n >= 2
}

// namespaceOf is the namespace of an entity slug ("place/paris" is
// "place"; a leading @ is the mention syntax and is dropped).
func namespaceOf(slug string) string {
	ns, _, ok := strings.Cut(strings.TrimPrefix(slug, "@"), "/")
	if !ok {
		return ""
	}
	return ns
}

// shortQuestion reports whether the query is one short factual question:
// it ends with a question mark, or opens with a question word of the
// supported languages, and holds few words.
func shortQuestion(query string, tokens, codes []string) bool {
	if len(strings.Fields(query)) > maxShortQuestionWords || len(tokens) == 0 {
		return false
	}
	if strings.HasSuffix(strings.TrimSpace(query), "?") || strings.HasSuffix(strings.TrimSpace(query), "؟") {
		return true
	}
	for _, code := range codes {
		for _, m := range compiled[code].question {
			if m.startsWith(tokens) {
				return true
			}
		}
	}
	return false
}
