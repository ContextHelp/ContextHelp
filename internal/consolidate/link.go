package consolidate

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// maxGram is the longest run of query words tried as one name.
const maxGram = 5

// maxQueryTokens bounds the words of a query the n-grams are cut from.
const maxQueryTokens = 24

// minUnigram is the fewest characters of a single word taken as a name.
const minUnigram = 3

type gram struct {
	norm       string
	text       string
	start, end int // token range, end exclusive
}

// queryGrams are the n-grams of the query's words that could name an
// entity, longest first, then by position. A single function word or a
// run that starts or ends on one is not a name.
func queryGrams(query string) []gram {
	tokens := ftsq.Tokenize(query)
	if len(tokens) > maxQueryTokens {
		tokens = tokens[:maxQueryTokens]
	}
	var out []gram
	for n := min(maxGram, len(tokens)); n >= 1; n-- {
		for i := 0; i+n <= len(tokens); i++ {
			run := tokens[i : i+n]
			if doclang.IsFunctionWord(run[0]) || doclang.IsFunctionWord(run[n-1]) {
				continue
			}
			text := strings.Join(run, " ")
			if n == 1 && utf8.RuneCountInString(text) < minUnigram {
				continue
			}
			norm := entitylabel.Norm(text)
			if norm == "" {
				continue
			}
			out = append(out, gram{norm: norm, text: text, start: i, end: i + n})
		}
	}
	return out
}

// LinkQuery links the query to entities: the n-grams of its words matched
// on entity_labels.norm in any language, longest names first, never two
// names over the same words. At most max entities come back, each with
// the labels the viewer sees in every language and the slugs a merge put
// under it. A viewer who may not see entities links none.
func LinkQuery(ctx context.Context, es storage.EntityStore, query string, max int) ([]QueryEntity, error) {
	if es == nil || max <= 0 {
		return nil, nil
	}
	var out []QueryEntity
	taken := map[int]bool{}
	seen := map[string]bool{}
	for _, g := range queryGrams(query) {
		if len(out) >= max {
			break
		}
		if overlaps(taken, g) {
			continue
		}
		labels, err := es.ListLabels(ctx, storage.LabelFilter{Norm: g.norm})
		if err != nil {
			return nil, fmt.Errorf("link query: labels of %q: %w", g.text, err)
		}
		canon := canonicalsOf(labels)
		if len(canon) == 0 {
			continue
		}
		matched := false
		for _, slug := range canon {
			if seen[slug] || len(out) >= max {
				continue
			}
			qe, ok, err := entityOf(ctx, es, slug, g.text)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			seen[slug] = true
			out = append(out, qe)
			matched = true
		}
		if matched {
			for i := g.start; i < g.end; i++ {
				taken[i] = true
			}
		}
	}
	return out, nil
}

func overlaps(taken map[int]bool, g gram) bool {
	for i := g.start; i < g.end; i++ {
		if taken[i] {
			return true
		}
	}
	return false
}

// canonicalsOf lists the canonical entities of labels, first seen first.
func canonicalsOf(labels []storage.EntityLabel) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range labels {
		c := l.Canonical
		if c == "" {
			c = l.EntitySlug
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// entityOf reads one canonical entity's labels and the slugs under it.
func entityOf(ctx context.Context, es storage.EntityStore, slug, matched string) (QueryEntity, bool, error) {
	labels, err := es.Labels(ctx, slug)
	if errors.Is(err, storage.ErrNotFound) {
		return QueryEntity{}, false, nil
	}
	if err != nil {
		return QueryEntity{}, false, fmt.Errorf("link query: labels of %s: %w", slug, err)
	}
	qe := QueryEntity{Slug: slug, Matched: matched, Labels: labels, Members: []string{slug}}
	seen := map[string]bool{slug: true}
	for _, l := range labels {
		if l.Namespace != "" && qe.Namespace == "" && (l.Canonical == slug || l.EntitySlug == slug) {
			qe.Namespace = l.Namespace
		}
		if !seen[l.EntitySlug] {
			seen[l.EntitySlug] = true
			qe.Members = append(qe.Members, l.EntitySlug)
		}
	}
	sort.Strings(qe.Members[1:])
	return qe, true, nil
}

// LabelTexts are the distinct label strings of the entities, all
// languages, in entity order: what an FTS query adds to reach the
// documents that name them differently.
func LabelTexts(ents []QueryEntity) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range ents {
		for _, l := range e.Labels {
			if l.Kind == storage.LabelKindFormer || seen[l.Norm] {
				continue
			}
			seen[l.Norm] = true
			out = append(out, l.Label)
		}
	}
	return out
}
