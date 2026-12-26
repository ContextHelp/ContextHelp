package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// Find modes.
const (
	FindModeFTS    = "fts"
	FindModeVector = "vector"
	FindModeHybrid = "hybrid"
)

// DefaultFindLimit is the result limit of a find request that sets none.
const DefaultFindLimit = 10

// findDateLayout is the layout of FindFilter's Since and Until.
const findDateLayout = "2006-01-02"

// ParseInstant reads an RFC 3339 timestamp or a YYYY-MM-DD date,
// normalized to UTC. A date names a whole UTC day: a lower bound is its
// first instant, an upper bound (upper) the first instant of the next day,
// so created bounds are half-open: since <= created < until.
func ParseInstant(v string, upper bool) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(findDateLayout, v); err == nil {
		if upper {
			t = t.AddDate(0, 0, 1)
		}
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unparseable instant %q", v)
}

// ErrInvalidFind marks a find request dpkms refuses as malformed. The
// wrapping error says which field is wrong.
var ErrInvalidFind = errors.New("invalid find request")

// SemanticUnavailableError is returned when the semantic leg cannot run
// and fallback_to_fts is off, so the search fails instead of degrading to
// full-text. Report says why and names the model when there is one.
type SemanticUnavailableError struct {
	Report retrieval.SemanticReport
}

func (e *SemanticUnavailableError) Error() string {
	return fmt.Sprintf("semantic search unavailable (%s) and fallback_to_fts is false: %s", e.Report.Status, e.Report.Detail)
}

// FindRequest is the body of POST /api/v1/find. The caller resolves its
// profile and search strategy and sends the values (ADR-077 §6); dpkms
// does not read a second copy of that configuration.
type FindRequest struct {
	// Query is the search text. Required.
	Query string `json:"query"`
	// Mode is fts, vector or hybrid; empty means hybrid.
	Mode string `json:"mode,omitempty"`
	// Limit caps the result list; 0 means DefaultFindLimit.
	Limit int `json:"limit,omitempty"`
	// Profile is the caller's focus profile: a lens, never a filter. It
	// does not narrow any leg or the facet counts; what a search can see
	// is the viewer's scope alone (ADR-080), and objects of every
	// profile, or none, are candidates whatever Profile says. A name
	// that breaks the profile name rule is refused.
	Profile string `json:"profile,omitempty"`
	// Filter narrows every leg to objects matching its metadata facets.
	Filter FindFilter `json:"filter,omitzero"`
	// Search holds the resolved retrieval knobs. A knob left out takes
	// its built-in default (config.DefaultSearchConfig).
	Search FindSearch `json:"search,omitzero"`
	// Explain adds a per-result score breakdown. It applies to hybrid
	// mode only; other modes ignore it.
	Explain bool `json:"explain,omitempty"`
	// Facets adds metadata type counts over the objects Filter matches,
	// and stance counts over the caller's own (StanceFacets).
	Facets bool `json:"facets,omitempty"`
	// Trace asks for the search trace a search graph is built from:
	// every candidate the search scored, with its stage. Hybrid mode
	// only; any other mode is an ErrInvalidFind. In-process callers
	// only: it is not part of the request body.
	Trace bool `json:"-"`
	// RecordHistory records the executed search in the caller's search
	// history (US-0055). Only the surfaces where a person types a query
	// set it (POST /find, unless its body sends "history": false); the
	// MCP search tool and internal callers do not, so an agent's queries
	// never land in the owner's history. Not part of the request body.
	RecordHistory bool `json:"-"`
}

// FindFilter is find's filter: tag selection, creation bounds and metadata
// facets.
type FindFilter struct {
	// Tagged selects by tag in the internal/tagfilter grammar: "a,b" any,
	// "+a,+b" all, "+a,b" a required, b optional; results matching more of the listed
	// tags rank first, within each full-text reading when full text answers
	// alone.
	Tagged string `json:"tagged,omitempty"`
	// Since and Until bound created_at, half-open (since <= created <
	// until): an RFC 3339 timestamp or a YYYY-MM-DD date, a UTC day; a date
	// Until is the start of the next day.
	Since      string `json:"since,omitempty"`
	Until      string `json:"until,omitempty"`
	MetaType   string `json:"meta_type,omitempty"`
	Topic      string `json:"topic,omitempty"`
	Person     string `json:"person,omitempty"`
	SourceType string `json:"source_type,omitempty"`
	// MentionedSince and MentionedUntil are dates (YYYY-MM-DD) compared
	// with an object's dates_mentioned.
	MentionedSince string `json:"mentioned_since,omitempty"`
	MentionedUntil string `json:"mentioned_until,omitempty"`
}

// FindSearch is the resolved search strategy a find request carries. Nil
// fields take the built-in default.
type FindSearch struct {
	// RRFK is the Reciprocal Rank Fusion rank constant.
	RRFK *int `json:"rrf_k,omitempty"`
	// FTSWeight and VectorWeight weight each leg's RRF contribution.
	FTSWeight    *float64 `json:"fts_weight,omitempty"`
	VectorWeight *float64 `json:"vector_weight,omitempty"`
	// FTSPool and VectorPool are each leg's candidate pool size.
	FTSPool    *int `json:"fts_pool,omitempty"`
	VectorPool *int `json:"vector_pool,omitempty"`
	// MinScore drops hybrid results scoring below it.
	MinScore *float64 `json:"min_score,omitempty"`
	// FallbackToFTS, when false, fails a vector or hybrid search whose
	// semantic leg cannot run instead of answering full-text only.
	FallbackToFTS *bool `json:"fallback_to_fts,omitempty"`
	// The reranker's additive signal weights.
	MentionBoostPerMention *float64 `json:"mention_boost_per_mention,omitempty"`
	MaxMentionBoost        *float64 `json:"max_mention_boost,omitempty"`
	DirectBacklinkBoost    *float64 `json:"direct_backlink_boost,omitempty"`
	HopBacklinkBoost       *float64 `json:"hop_backlink_boost,omitempty"`
}

// FindResult is the response of POST /api/v1/find.
type FindResult struct {
	Query string `json:"query"`
	// Mode is the mode that ran.
	Mode string `json:"mode"`
	// Objects are the results, best first. Never null.
	Objects []*storage.KnowledgeObject `json:"objects"`
	// Total is len(Objects).
	Total int `json:"total"`
	// Diagnostics reports candidate counts, the threshold, staleness and
	// the semantic leg. Zero-valued, with no semantic report, for fts.
	Diagnostics SearchDiagnostics `json:"diagnostics"`
	// Explain holds one score breakdown per object, in Objects order,
	// when explain was requested in hybrid mode.
	Explain []FindExplanation `json:"explain,omitempty"`
	// Facets maps metadata type to object count, when requested.
	Facets map[string]int `json:"facets,omitempty"`
	// StanceFacets maps each stance to the number of the caller's own
	// objects Filter matches that hold it, when facets were requested
	// (Service.StanceFacets). Absent for a restricted viewer.
	StanceFacets map[string]int `json:"stance_facets,omitempty"`
	// Trace is the search trace, when requested. Never encoded.
	Trace *SearchTrace `json:"-"`
}

// FindExplanation is the score breakdown of one find result.
type FindExplanation struct {
	ID           string                     `json:"id"`
	Breakdown    ScoreBreakdown             `json:"score_breakdown"`
	DocumentView storage.DocumentProjection `json:"document_view"`
}

// Find runs a find request; with Trace set it also returns the hybrid
// search trace search graphs are built from. sem reaches the default embedding model's
// index for vector and hybrid modes; its provider embeds the query here,
// where dpkms runs. A malformed request is an ErrInvalidFind; a semantic
// leg that cannot run with fallback_to_fts off is a
// *SemanticUnavailableError.
func (s *Service) Find(ctx context.Context, req FindRequest, sem retrieval.SemanticSource) (*FindResult, error) {
	mode, filter, cfg, err := resolveFind(req)
	if err != nil {
		return nil, err
	}
	res := &FindResult{Query: req.Query, Mode: mode}

	switch {
	case mode == FindModeHybrid && (req.Explain || req.Trace):
		var env *HybridSearchResult
		if req.Trace {
			env, err = s.HybridSearchExplainFilteredWithTrace(ctx, req.Query, filter, sem, cfg)
		} else {
			env, err = s.HybridSearchExplainFilteredWithDiagnostics(ctx, req.Query, filter, sem, cfg)
		}
		if err != nil {
			return nil, err
		}
		res.Diagnostics = env.Diagnostics
		res.Trace = env.Trace
		res.Objects = make([]*storage.KnowledgeObject, len(env.Results))
		for i, r := range env.Results {
			res.Objects[i] = r.Object
		}
		if req.Explain {
			res.Explain = make([]FindExplanation, len(env.Results))
			for i, r := range env.Results {
				res.Explain[i] = FindExplanation{ID: r.Object.ID, Breakdown: r.Breakdown, DocumentView: r.DocumentView}
			}
		}
	case mode == FindModeHybrid:
		res.Objects, res.Diagnostics, err = s.HybridSearchFilteredWithDiagnostics(ctx, req.Query, filter, sem, cfg)
	case mode == FindModeVector:
		res.Objects, res.Diagnostics, err = s.SemanticSearchFiltered(ctx, req.Query, filter, sem, cfg)
	default: // fts: diagnostics stay zero, with no semantic report.
		res.Objects, err = s.FindByTextFiltered(ctx, req.Query, filter)
	}
	if err != nil {
		return nil, err
	}
	if res.Objects == nil {
		res.Objects = []*storage.KnowledgeObject{}
	}
	res.Total = len(res.Objects)

	if req.Facets {
		if res.Facets, err = s.FacetCounts(ctx, filter); err != nil {
			return nil, fmt.Errorf("find facets: %w", err)
		}
		if res.StanceFacets, err = s.StanceFacets(ctx, filter); err != nil {
			return nil, fmt.Errorf("find facets: %w", err)
		}
	}
	if req.RecordHistory && !req.Trace { // a trace run is not a query the user typed
		s.RecordSearchHistory(ctx, req.Query, req.Profile, executedFindMode(res), res.Total)
	}
	return res, nil
}

// resolveFind validates req and resolves its mode, filter and search
// config.
func resolveFind(req FindRequest) (string, storage.ObjectFilter, config.SearchConfig, error) {
	var zero storage.ObjectFilter
	invalid := func(format string, args ...any) (string, storage.ObjectFilter, config.SearchConfig, error) {
		return "", zero, config.SearchConfig{}, fmt.Errorf("%w: %s", ErrInvalidFind, fmt.Sprintf(format, args...))
	}
	if strings.TrimSpace(req.Query) == "" {
		return invalid("query is required")
	}
	mode := req.Mode
	switch mode {
	case "":
		mode = FindModeHybrid
	case FindModeFTS, FindModeVector, FindModeHybrid:
	default:
		return invalid("mode %q: want fts, vector or hybrid", req.Mode)
	}
	if req.Trace && mode != FindModeHybrid {
		return invalid("a search trace is always hybrid, not mode %q", req.Mode)
	}
	if req.Limit < 0 {
		return invalid("limit must not be negative")
	}
	if err := checkProfileName(req.Profile); err != nil {
		return invalid("%v", err)
	}
	filter := storage.ObjectFilter{
		Limit:          req.Limit,
		MetadataType:   req.Filter.MetaType,
		MetadataTopic:  req.Filter.Topic,
		MetadataPerson: req.Filter.Person,
		SourceType:     req.Filter.SourceType,
	}
	if filter.Limit == 0 {
		filter.Limit = DefaultFindLimit
	}
	if req.Filter.Tagged != "" {
		tags, err := tagfilter.Parse([]string{req.Filter.Tagged})
		if err != nil {
			return invalid("filter.tagged: %v", err)
		}
		filter.Tags = tags
	}
	for _, d := range []struct {
		name, value string
		dest        **time.Time
	}{{"filter.mentioned_since", req.Filter.MentionedSince, &filter.MetadataSince}, {"filter.mentioned_until", req.Filter.MentionedUntil, &filter.MetadataUntil}} {
		if d.value == "" {
			continue
		}
		t, err := time.Parse(findDateLayout, d.value)
		if err != nil {
			return invalid("%s %q: want a date as YYYY-MM-DD", d.name, d.value)
		}
		*d.dest = &t
	}
	for _, d := range []struct {
		name, value string
		dest        **time.Time
		upper       bool
	}{{"filter.since", req.Filter.Since, &filter.After, false}, {"filter.until", req.Filter.Until, &filter.Before, true}} {
		if d.value == "" {
			continue
		}
		t, err := ParseInstant(d.value, d.upper)
		if err != nil {
			return invalid("%s %q: want an RFC 3339 timestamp or YYYY-MM-DD", d.name, d.value)
		}
		*d.dest = &t
	}
	cfg, err := req.Search.apply(config.DefaultSearchConfig())
	if err != nil {
		return invalid("%v", err)
	}
	return mode, filter, cfg, nil
}

// apply overlays the set knobs on base and validates them.
func (k FindSearch) apply(base config.SearchConfig) (config.SearchConfig, error) {
	out := base
	for _, p := range []struct {
		name string
		v    *int
		dest *int
	}{
		{"search.rrf_k", k.RRFK, &out.RRF.K},
		{"search.fts_pool", k.FTSPool, &out.CandidatePool.FTS},
		{"search.vector_pool", k.VectorPool, &out.CandidatePool.Vector},
	} {
		if p.v == nil {
			continue
		}
		if *p.v <= 0 {
			return out, fmt.Errorf("%s must be positive", p.name)
		}
		*p.dest = *p.v
	}
	for _, p := range []struct {
		name string
		v    *float64
		dest *float64
	}{
		{"search.fts_weight", k.FTSWeight, &out.RRF.FTSWeight},
		{"search.vector_weight", k.VectorWeight, &out.RRF.VectorWeight},
		{"search.min_score", k.MinScore, &out.MinScore},
		{"search.mention_boost_per_mention", k.MentionBoostPerMention, &out.Reranker.MentionBoostPerMention},
		{"search.max_mention_boost", k.MaxMentionBoost, &out.Reranker.MaxMentionBoost},
		{"search.direct_backlink_boost", k.DirectBacklinkBoost, &out.Reranker.DirectBacklinkBoost},
		{"search.hop_backlink_boost", k.HopBacklinkBoost, &out.Reranker.HopBacklinkBoost},
	} {
		if p.v == nil {
			continue
		}
		if *p.v < 0 {
			return out, fmt.Errorf("%s must not be negative", p.name)
		}
		*p.dest = *p.v
	}
	if k.FallbackToFTS != nil {
		out.FallbackToFTS = *k.FallbackToFTS
	}
	return out, nil
}

// executedFindMode is the mode that answered: the requested one, or fts
// when a vector or hybrid search fell back to full-text because its
// semantic leg could not run.
func executedFindMode(res *FindResult) string {
	if rep := res.Diagnostics.Semantic; res.Mode != FindModeFTS && rep != nil && !rep.OK() {
		return FindModeFTS
	}
	return res.Mode
}
