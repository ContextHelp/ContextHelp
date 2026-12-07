package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrInvalidConsolidate marks a consolidate request dpkms refuses as
// malformed: an empty query, an unsupported language, a bad cursor, a
// filter that does not parse.
var ErrInvalidConsolidate = errors.New("invalid consolidate request")

// ConsolidateRequest is the body of POST /api/v1/consolidate. The query
// is searched as find searches it; the filter and search knobs are find's.
type ConsolidateRequest struct {
	// Query is the question or topic. Required.
	Query string `json:"query"`
	// Language is the output language; empty takes the instance's.
	Language string `json:"language,omitempty"`
	// Filter narrows the seed search, as in find.
	Filter FindFilter `json:"filter,omitzero"`
	// Search holds find's retrieval knobs for the seed search.
	Search FindSearch `json:"search,omitzero"`
	// Collections scopes consolidation strictly to objects in these
	// collections (by name or ID).
	Collections []string `json:"collections,omitempty"`
	// Objects scopes consolidation strictly to these object IDs.
	Objects []string `json:"objects,omitempty"`
	// Limit is how many statements a page returns; 0 takes
	// knowledge.consolidate.max_statements.
	Limit int `json:"limit,omitempty"`
	// Cursor continues an earlier page of the same request.
	Cursor string `json:"cursor,omitempty"`
	// Translate asks for each statement in the output language (text_main),
	// written by the instance's language model, local or, under the compose
	// rules, hosted. translation says what was and was not translated.
	Translate bool `json:"translate,omitempty"`
}

// ConsolidateResult is the response of POST /api/v1/consolidate.
type ConsolidateResult struct {
	*consolidate.KnowledgeSet
	// Semantic reports whether the seed search's vector leg ran.
	Semantic *retrieval.SemanticReport `json:"semantic,omitempty"`
}

// Consolidate builds the knowledge set of a query: the seed is the hybrid
// search's top objects, with the full-text leg reading the question's
// content words and every language's labels of the entities it names; the
// set is every statement the entities' claims make, with duplicates
// merged and conflicts kept whole. It runs no model but the query
// embedding, unless the request asks for a translation. Everything reads
// through the caller's viewer.
func (s *Service) Consolidate(ctx context.Context, req ConsolidateRequest, sem retrieval.SemanticSource) (*ConsolidateResult, error) {
	if strings.TrimSpace(req.Query) == "" {
		return nil, fmt.Errorf("%w: query is required", ErrInvalidConsolidate)
	}
	lang, err := s.Cfg.ResolveLanguage(req.Language)
	if err != nil {
		return nil, fmt.Errorf("%w: language: %w", ErrInvalidConsolidate, err)
	}
	if req.Limit < 0 {
		return nil, fmt.Errorf("%w: limit must not be negative", ErrInvalidConsolidate)
	}
	lim := consolidateLimits(s.Cfg.Knowledge.Consolidate)
	if req.Limit > 0 {
		lim.Statements = req.Limit
	}
	allowed, scoped, err := s.resolveScopeObjects(ctx, req.Collections, req.Objects)
	if err != nil {
		return nil, err
	}
	// The search may rank entity pages or out-of-scope objects among its
	// best; ask for a wider window when scoped so in-scope objects remain
	// reachable with their hybrid scores.
	searchLimit := lim.Seed * 3
	if scoped && searchLimit < 200 {
		searchLimit = 200
	}
	_, filter, searchCfg, err := resolveFind(FindRequest{Query: req.Query, Limit: searchLimit, Filter: req.Filter, Search: req.Search})
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidConsolidate, strings.TrimPrefix(err.Error(), ErrInvalidFind.Error()+": "))
	}
	searchCfg.MinScore = 0 // the seed keeps every scored candidate

	store := s.Store(ctx)
	entitled := s.mayReadEntities(ctx)
	deps := consolidate.Deps{
		Objects: store.Objects(), Entities: store.Entities(), Edges: store.Edges(),
		Entitled: entitled, Restricted: !viewerUnrestricted(ctx),
	}
	linked, seed, env, err := s.seedConsolidation(ctx, store, deps, req, filter, searchCfg, sem, lim, allowed, scoped)
	if err != nil {
		return nil, err
	}
	set, err := consolidate.Build(ctx, deps, consolidate.Input{
		Query: req.Query, Language: lang, Seed: seed, Linked: linked,
		AllowedObjects: allowed, Cursor: req.Cursor, Limits: lim,
	})
	if errors.Is(err, consolidate.ErrInvalidCursor) {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConsolidate, err)
	}
	if err != nil {
		return nil, err
	}
	if req.Translate {
		s.translateSet(ctx, set, lang)
	}
	res := &ConsolidateResult{KnowledgeSet: set}
	if env != nil && env.Diagnostics.Semantic != nil {
		rep := *env.Diagnostics.Semantic
		res.Semantic = &rep
	}
	return res, nil
}

func (s *Service) seedConsolidation(
	ctx context.Context,
	store storage.StorageDriver,
	deps consolidate.Deps,
	req ConsolidateRequest,
	filter storage.ObjectFilter,
	searchCfg config.SearchConfig,
	sem retrieval.SemanticSource,
	lim consolidate.Limits,
	allowed map[string]bool,
	scoped bool,
) ([]consolidate.QueryEntity, []consolidate.SeedObject, *HybridSearchResult, error) {
	if scoped && len(allowed) == 0 {
		return nil, nil, nil, nil
	}
	var linked []consolidate.QueryEntity
	var err error
	if deps.Entitled {
		if linked, err = consolidate.LinkQuery(ctx, deps.Entities, req.Query, lim.QueryEntities); err != nil {
			return nil, nil, nil, err
		}
	}
	ftsQuery, err := consolidateFTSQuery(ctx, req.Query, linked)
	if err != nil {
		return nil, nil, nil, err
	}
	var env *HybridSearchResult
	if ftsQuery == "" {
		env, err = s.hybridSearchWith(ctx, req.Query, filter, sem, searchCfg, false, ftsPlan{})
	} else {
		env, err = s.hybridSearchWith(ctx, req.Query, filter, sem, searchCfg, false, ftsPlan{query: ftsQuery, any: true, set: true})
	}
	if err != nil {
		return nil, nil, nil, err
	}
	seed := buildConsolidateSeed(ctx, store, env.Results, allowed, scoped, lim.Seed, req.Filter != (FindFilter{}))
	return linked, seed, env, nil
}

// consolidateLimits reads the configured bounds; zero fields take the
// ADR's defaults.
func consolidateLimits(c config.KnowledgeConsolidateConfig) consolidate.Limits {
	return consolidate.Limits{
		Seed: c.Seed, QueryEntities: c.MaxQueryEntities, Entities: c.MaxEntities,
		HubFraction: c.HubFraction, Candidates: c.MaxCandidates, Statements: c.MaxStatements,
		Evidence: c.MaxEvidence, PerObject: c.MaxPerObject,
	}.WithDefaults()
}

// viewerUnrestricted reports whether the caller is the owner. A context
// with no viewer is the system or the owner's terminal, as mayReadEntities
// reads it.
func viewerUnrestricted(ctx context.Context) bool {
	v, ok := sharing.FromContext(ctx)
	return !ok || v.IsUnrestricted()
}

// consolidateFTSQuery is the full-text leg of the seed search: the content
// words of the question (the function and question words of its language
// removed) and, through the alias seam, every language's label of the
// entities it names. The leg matches any of them, ranked by bm25.
func consolidateFTSQuery(ctx context.Context, query string, linked []consolidate.QueryEntity) (string, error) {
	words := doclang.QueryContentWords(query)
	if len(words) == 0 {
		return "", nil
	}
	base := strings.Join(words, " ")
	expanded, err := search.ExpandQuery(ctx, base, entityLabelResolver{linked: linked})
	if err != nil {
		return "", fmt.Errorf("consolidate: %w", err)
	}
	return expanded, nil
}

// entityLabelResolver is a search.AliasResolver over the entities a query
// names: a word of the name the query used resolves to every label of the
// entity in every language, function words removed.
type entityLabelResolver struct {
	linked []consolidate.QueryEntity
}

// ResolveAliases implements search.AliasResolver.
func (r entityLabelResolver) ResolveAliases(_ context.Context, terms []string) (map[string][]string, error) {
	out := map[string][]string{}
	for _, t := range terms {
		low := strings.ToLower(t)
		for _, e := range r.linked {
			if !containsWord(e.Matched, low) {
				continue
			}
			for _, l := range e.Labels {
				if l.Kind == storage.LabelKindFormer {
					continue
				}
				if label := contentOnly(l.Label); label != "" {
					out[t] = append(out[t], label)
				}
			}
		}
	}
	return out, nil
}

func containsWord(phrase, word string) bool {
	for _, w := range ftsq.Tokenize(phrase) {
		if strings.ToLower(w) == word {
			return true
		}
	}
	return false
}

// contentOnly drops the function words of a label.
func contentOnly(label string) string {
	var keep []string
	for _, w := range ftsq.Tokenize(label) {
		if !doclang.IsFunctionWord(w) {
			keep = append(keep, w)
		}
	}
	return strings.Join(keep, " ")
}
