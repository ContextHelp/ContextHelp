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

// contentPass is the reading for the objects holding every content word of
// query. A quoted query is never relaxed.
func contentPass(query string) []ftsPass {
	if strings.ContainsAny(query, quotes) {
		return nil
	}
	content := doclang.ContentQuery(query)
	if slices.Equal(ftsq.Tokenize(content), ftsq.Tokenize(query)) {
		return nil
	}
	return []ftsPass{{query: content}}
}

// anyWordPasses are the readings for the objects holding any word of query:
// its content words first, then every word typed, so a word taken for
// grammar is still searched. A quoted query is never relaxed.
func anyWordPasses(query string) []ftsPass {
	if strings.ContainsAny(query, quotes) {
		return nil
	}
	content := doclang.ContentQuery(query)
	var passes []ftsPass
	if len(strings.Fields(content)) > 1 {
		passes = append(passes, ftsPass{query: content, any: true})
	}
	if !slices.Equal(ftsq.Tokenize(content), ftsq.Tokenize(query)) {
		passes = append(passes, ftsPass{query: query, any: true})
	}
	return passes
}

// ftsAll is the full-text leg as the only leg: ftsStrict widened to the
// objects holding any word.
func (s *Service) ftsAll(ctx context.Context, query string, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	objs, err := s.ftsStrict(ctx, query, filter)
	if err != nil {
		return nil, err
	}
	return s.ftsWiden(ctx, objs, anyWordPasses(query), filter)
}

// ftsStrict is up to filter.Limit objects: those holding every word of
// query, then those holding every content word, each set in its own
// relevance order. It is the full-text leg beside a vector leg: rank fusion
// would lift an object sharing one word of a question over the vector leg's
// best hit, so partial matches wait for ftsAll.
func (s *Service) ftsStrict(ctx context.Context, query string, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	objs, err := s.Store(ctx).Objects().FTSSearch(ctx, query, filter)
	if err != nil {
		return nil, err
	}
	return s.ftsWiden(ctx, objs, contentPass(query), filter)
}

// ftsWiden appends to objs, up to the filter's limit, what each pass adds.
// Every pass goes through the caller's store, so a restricted viewer only
// ever matches what it may see.
func (s *Service) ftsWiden(ctx context.Context, objs []*storage.KnowledgeObject, passes []ftsPass, filter storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultFTSLimit
	}
	seen := make(map[string]bool, len(objs))
	for _, o := range objs {
		seen[o.ID] = true
	}
	for _, p := range passes {
		if len(objs) >= limit {
			break
		}
		f := filter
		f.FTSAny = p.any
		more, err := s.Store(ctx).Objects().FTSSearch(ctx, p.query, f)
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
