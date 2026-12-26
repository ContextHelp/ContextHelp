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
	any   bool
}

// relaxedPasses are the readings tried when the objects holding every word
// of query do not fill the result: first the ones holding every content
// word, then, with anyWord, the ones holding any of them. A quoted query is
// never relaxed.
func relaxedPasses(query string, anyWord bool) []ftsPass {
	if strings.ContainsAny(query, quotes) {
		return nil
	}
	content := doclang.ContentQuery(query)
	var passes []ftsPass
	if !slices.Equal(ftsq.Tokenize(content), ftsq.Tokenize(query)) {
		passes = append(passes, ftsPass{query: content})
	}
	if anyWord && len(strings.Fields(content)) > 1 {
		passes = append(passes, ftsPass{query: content, any: true})
	}
	return passes
}

// ftsAll is ftsRanked with every reading: full text as the only leg.
func (s *Service) ftsAll(ctx context.Context, query string, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	return s.ftsRanked(ctx, query, filter, true)
}

// ftsRanked is the full-text leg of a search: up to filter.Limit objects,
// those holding every word of query first, in relevance order, then the
// ones a relaxed reading adds (relaxedPasses), each set in its own
// relevance order. So a question finds documents and a precise query keeps
// its exact matches on top. anyWord is false when a vector leg answers
// beside this one: rank fusion would lift an object sharing one word of the
// question over the vector leg's best hit. Every reading goes through the caller's store,
// so a restricted viewer only ever matches what it may see.
func (s *Service) ftsRanked(ctx context.Context, query string, filter storage.ObjectFilter, anyWord bool) ([]*storage.KnowledgeObject, error) {
	store := s.Store(ctx).Objects()
	objs, err := store.FTSSearch(ctx, query, filter)
	if err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultFTSLimit
	}
	if len(objs) >= limit {
		return objs, nil
	}
	seen := make(map[string]bool, len(objs))
	for _, o := range objs {
		seen[o.ID] = true
	}
	for _, p := range relaxedPasses(query, anyWord) {
		f := filter
		f.FTSAny = p.any
		more, err := store.FTSSearch(ctx, p.query, f)
		if err != nil {
			return nil, err
		}
		for _, o := range more {
			if len(objs) < limit && !seen[o.ID] {
				seen[o.ID] = true
				objs = append(objs, o)
			}
		}
	}
	return objs, nil
}
