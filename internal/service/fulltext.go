package service

import (
	"context"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// defaultFTSLimit is the drivers' FTSSearch limit when a filter sets none.
const defaultFTSLimit = 50

// quotes marks a query as asking for exactly the words it holds.
const quotes = `"“”«»`

// ftsPass is one reading of a query by the full-text index.
type ftsPass struct {
	query string
	match storage.FTSMatch
	// few, when set, is the most objects the reading may find and still
	// count: one that finds more says nothing and adds none.
	few int
}

// A code the query names joins the fused ranking when at most maxCodeHolders
// objects hold it: one held by more picks out none of them. No more than
// maxCodeReads codes of a query are looked up.
const (
	maxCodeHolders = 10
	maxCodeReads   = 5
)

// contentOf is what relaxed readings search for: the query without its
// grammar words. A quoted query is never relaxed, and one made of grammar
// words alone has nothing to relax to; both return "".
func contentOf(query string) string {
	if strings.ContainsAny(query, quotes) {
		return ""
	}
	return doclang.ContentQuery(query)
}

// contentPass is the reading for the objects holding every content word of
// query.
func contentPass(query string) []ftsPass {
	content := contentOf(query)
	if content == "" || slices.Equal(ftsq.Tokenize(content), ftsq.Tokenize(query)) {
		return nil
	}
	return []ftsPass{{query: content, match: storage.FTSAllWords}}
}

// anyWordPass is the reading for the objects holding any content word of
// query. A grammar word alone never matches.
func anyWordPass(query string) []ftsPass {
	content := contentOf(query)
	if len(strings.Fields(content)) < 2 {
		return nil
	}
	return []ftsPass{{query: content, match: storage.FTSAnyWord}}
}

// besideVectorPasses are the partial readings of query that join the fused
// ranking beside a vector leg: any code it names, then three content words
// in four. Looser readings put objects sharing a name or a common word above
// the vector leg's hits, most of all across languages, so they stay with
// ftsAll.
func besideVectorPasses(query string) []ftsPass {
	content := contentOf(query)
	var passes []ftsPass
	codes := ftsq.CodeWords(content)
	for _, code := range codes[:min(len(codes), maxCodeReads)] {
		passes = append(passes, ftsPass{query: code, match: storage.FTSAnyWord, few: maxCodeHolders})
	}
	// Under four words, most is all, which contentPass already read.
	if len(strings.Fields(content)) >= 4 {
		passes = append(passes, ftsPass{query: content, match: storage.FTSMostWords})
	}
	return passes
}

// ftsHits are full-text results, fullest reading first, and for each object
// the reading that found it. A partial match never goes above a fuller one,
// so whatever reorders the results reorders them within a reading.
type ftsHits struct {
	objs  []*storage.KnowledgeObject
	match map[string]storage.FTSMatch
}

// ftsAll is the full-text leg as the only leg: ftsStrict widened to the
// objects holding any content word.
func (s *Service) ftsAll(ctx context.Context, query string, filter storage.ObjectFilter) (ftsHits, error) {
	hits, err := s.ftsStrict(ctx, query, filter)
	if err != nil {
		return ftsHits{}, err
	}
	return s.ftsWiden(ctx, hits, anyWordPass(query), filter)
}

// ftsStrict is up to filter.Limit objects: those holding every word of
// query, then those holding every content word, each set in its own
// relevance order.
func (s *Service) ftsStrict(ctx context.Context, query string, filter storage.ObjectFilter) (ftsHits, error) {
	objs, err := s.Store(ctx).Objects().FTSSearch(ctx, query, filter)
	if err != nil {
		return ftsHits{}, err
	}
	hits := ftsHits{objs: objs, match: map[string]storage.FTSMatch{}}
	return s.ftsWiden(ctx, hits, contentPass(query), filter)
}

// ftsWiden appends to hits, up to the filter's limit, what each pass adds.
// Every pass goes through the caller's store, so a restricted viewer only
// ever matches what it may see.
func (s *Service) ftsWiden(ctx context.Context, hits ftsHits, passes []ftsPass, filter storage.ObjectFilter) (ftsHits, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultFTSLimit
	}
	seen := make(map[string]bool, len(hits.objs))
	for _, o := range hits.objs {
		seen[o.ID] = true
	}
	for _, p := range passes {
		if len(hits.objs) >= limit {
			break
		}
		f := filter
		f.FTSMatch = p.match
		if p.few > 0 {
			f.Limit = p.few + 1
		}
		more, err := s.Store(ctx).Objects().FTSSearch(ctx, p.query, f)
		if err != nil {
			return ftsHits{}, err
		}
		if p.few > 0 && len(more) > p.few {
			continue
		}
		for _, o := range more {
			if len(hits.objs) < limit && !seen[o.ID] {
				seen[o.ID] = true
				hits.match[o.ID] = p.match
				hits.objs = append(hits.objs, o)
			}
		}
	}
	return hits, nil
}
