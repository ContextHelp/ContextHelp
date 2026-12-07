package consolidate

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// maxPassagesPerObject bounds the passages one object without claims
// contributes.
const maxPassagesPerObject = 3

// maxPassagesOnTopic bounds the passages of an object the query is about:
// the figures and dates of a document on the topic are its facts.
const maxPassagesOnTopic = 80

// maxPassageRunes cuts a long sentence at the limit; the offsets then
// name the cut text, so the quote stays verbatim.
const maxPassageRunes = 400

type sentence struct {
	text       string
	start, end int // rune offsets in the source, end exclusive
}

// sentences splits text into sentences and lines with their rune offsets.
func sentences(text string) []sentence {
	r := []rune(text)
	var out []sentence
	start := 0
	flush := func(end int) {
		s, e := start, end
		for s < e && unicode.IsSpace(r[s]) {
			s++
		}
		for e > s && unicode.IsSpace(r[e-1]) {
			e--
		}
		if e > s {
			out = append(out, sentence{text: string(r[s:e]), start: s, end: e})
		}
		start = end
	}
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '\n':
			flush(i + 1)
		case '.', '!', '?', '؟', '…':
			if i+1 == len(r) || unicode.IsSpace(r[i+1]) {
				flush(i + 1)
			}
		}
	}
	flush(len(r))
	return out
}

// objectText is the text the offsets of an object's claims and passages
// are counted in.
func objectText(o *storage.KnowledgeObject) string {
	if o.RawContent != "" {
		return o.RawContent
	}
	return o.TextContent
}

// passages are the sentences of o that hold the most of terms, best
// first, at most max, skipping any that overlaps a range in covered. A
// sentence with fewer than need terms (at least one) is not a passage of
// the query, unless figures is set and it holds a number.
func passages(o *storage.KnowledgeObject, terms termSet, covered [][2]int, need int, figures bool, max int) []Evidence {
	text := objectText(o)
	if text == "" || len(terms) == 0 {
		return nil
	}
	type scored struct {
		s    sentence
		hits int
	}
	var all []scored
	for _, s := range sentences(text) {
		if overlapsRange(covered, s.start, s.end) || !sentenceLike(s.text) {
			continue
		}
		h := terms.hits(s.text)
		switch {
		case h > 0 && h >= need:
			all = append(all, scored{s, h})
		case figures && hasFigure(s.text):
			// An object about an entity the query names: a sentence with a
			// number or a date is a fact about it, whatever words it uses.
			all = append(all, scored{s, 0})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].hits != all[j].hits {
			return all[i].hits > all[j].hits
		}
		return all[i].s.start < all[j].s.start
	})
	if len(all) > max {
		all = all[:max]
	}
	docLang, _ := o.Metadata["doc_language"].(string)
	spans := transcriptSpans(o)
	out := make([]Evidence, 0, len(all))
	for _, a := range all {
		q, start, end := a.s.text, a.s.start, a.s.end
		if rs := []rune(q); len(rs) > maxPassageRunes {
			q, end = string(rs[:maxPassageRunes]), start+maxPassageRunes
		}
		lang := doclang.Detect(q).Code
		if lang == "" {
			lang = docLang
		}
		ev := Evidence{
			ObjectID: o.ID, Quote: q, QuoteStart: start, QuoteEnd: end,
			Lang: lang, Title: objectTitle(o),
		}
		applyTimestamp(&ev, spans)
		out = append(out, ev)
	}
	return out
}

// coveredShare is how much of a sentence one quote already in the set must
// span for the sentence to add nothing: a claim that quotes a clause of a
// sentence leaves the rest of its facts unsaid, and clauses quoted apart
// do not put a sentence's figures together.
const coveredShare = 0.9

// overlapsRange reports whether one of the ranges spans most of [start, end).
func overlapsRange(ranges [][2]int, start, end int) bool {
	if end <= start {
		return true
	}
	for _, r := range ranges {
		lo, hi := max(start, r[0]), min(end, r[1])
		if hi > lo && float64(hi-lo) >= coveredShare*float64(end-start) {
			return true
		}
	}
	return false
}

// objectTitle is the metadata title or the first summary.
func objectTitle(o *storage.KnowledgeObject) string {
	if t, ok := o.Metadata["title"].(string); ok && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	if len(o.Summaries) > 0 {
		return strings.TrimSpace(o.Summaries[0])
	}
	return ""
}

// hasFigure reports whether text holds a digit.
func hasFigure(text string) bool {
	return strings.ContainsFunc(text, unicode.IsDigit)
}

// sentenceLike reports whether text is long enough to state something: a
// heading or a label is not a passage.
func sentenceLike(text string) bool {
	return utf8.RuneCountInString(text) >= 20 && len(strings.Fields(text)) >= 4
}
