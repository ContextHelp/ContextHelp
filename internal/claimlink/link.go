// Package claimlink links the claims of an object to claims of other
// objects with typed relations (ADR-087 section 3): duplicates,
// complements, supersedes, contradicts. Candidates are claims about the
// same canonical entity, ranked by the cosine of their propositions; a
// local model judges them in batches; code, not the model, decides which
// claim is newer and flags figures that differ. Every pair is judged
// once, and the work is bounded per object.
package claimlink

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/numnorm"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// DetectedBy names the detector in an edge's provenance.
const DetectedBy = "claim_linker@1"

// EdgeJudged is the type of the marker edge that records a pair the model
// found unrelated, so the pair is not judged again. It is not a link:
// readers of links ask for the link types by name.
const EdgeJudged = "judged"

// Keys of a claim edge's metadata.
const (
	MetaDetectedBy = "detected_by"
	MetaModel      = "model"
	MetaConfidence = "confidence"
	MetaDetectedAt = "detected_at"
	MetaReason     = "reason"
	MetaLangs      = "langs"
	MetaObjects    = "objects"
	// MetaKeys are the stable keys of the two claims, in the edge's
	// from, to order: they keep the link valid across a re-derivation.
	MetaKeys = "stable_keys"
	// MetaJudgedFor is the object whose arrival judged the pair.
	MetaJudgedFor = "judged_for"
	// MetaOrderUnknown marks a supersedes verdict stored as contradicts
	// because the dates did not order the two claims.
	MetaOrderUnknown = "order_unknown"
	// MetaNumberMismatch marks a pair whose figures differ.
	MetaNumberMismatch = "number_mismatch"
	// MetaVerdict is the model's own relation word when code changed it.
	MetaVerdict = "model_verdict"
	// MetaAdmittedBy says why the pair was judged: "cosine" (the
	// vectors are alike) or "structure:<kinds>" (the claims state
	// different values of one measurement, over a lower cosine).
	MetaAdmittedBy = "admitted_by"
)

// Embedder turns a proposition into a vector. Model names the vector
// space, or says why there is none.
type Embedder interface {
	Model(ctx context.Context) (string, error)
	Embed(ctx context.Context, text string) ([]float32, error)
}

// Generator is the text model that judges a batch.
type Generator interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

// Source is where the linker finds candidates and keeps its edges.
type Source interface {
	// Candidates returns claims of other objects about a canonical
	// entity c is about, any language, at most limit of them.
	Candidates(ctx context.Context, c storage.Claim, limit int) ([]storage.Claim, error)
	// Judged returns the IDs of the claims c already has a link or a
	// judged marker with, in either direction.
	Judged(ctx context.Context, claimID string) (map[string]bool, error)
	// Save stores edges; an edge that is already stored is kept.
	Save(ctx context.Context, edges []*storage.Edge) error
}

// Config bounds and tunes one run; the zero value of a field is its
// default (config.ClaimLinkConfig).
type Config struct {
	CrossLanguageOnly bool
	MaxPairs          int
	MaxCalls          int
	Batch             int
	TopK              int
	Pool              int
	MinCosine         float64
	// StructureMinCosine is the lowest cosine at which two claims that
	// state different values of one measurement are judged although
	// their cosine is under MinCosine; a value not under MinCosine turns
	// the structural admission off. Zero is the default, 0.5.
	StructureMinCosine float64
	// QuoteCosine also compares the vectors of the two quotes and takes
	// the higher cosine: a terse proposition drops the date or the
	// figure that makes two statements alike.
	QuoteCosine bool
	CallTimeout time.Duration
}

func (c Config) withDefaults() Config {
	d := func(v *int, def int) {
		if *v <= 0 {
			*v = def
		}
	}
	d(&c.MaxPairs, 120)
	d(&c.MaxCalls, 12)
	d(&c.Batch, 8)
	d(&c.TopK, 8)
	d(&c.Pool, 200)
	if c.MinCosine <= 0 {
		c.MinCosine = 0.5
	}
	if c.StructureMinCosine <= 0 {
		c.StructureMinCosine = 0.5
	}
	if c.CallTimeout <= 0 {
		c.CallTimeout = 3 * time.Minute
	}
	return c
}

// Deps is what a run uses. Embedder and LLM are required; a run without
// either is the caller's no-op.
type Deps struct {
	Source   Source
	Embedder Embedder
	LLM      Generator
	// Model names the language model, for the edges' provenance.
	Model string
	// Now stamps detected_at; time.Now when nil.
	Now func() time.Time
}

// Result says what one run did.
type Result struct {
	// Claims is the claims of the object; Candidates the distinct pairs
	// that survived the filters; Skipped of them were already judged.
	Claims, Candidates, Skipped int
	// Judged is the pairs the model answered; Calls the model calls made
	// (failed ones too); Failed the pairs left unjudged by a failed call
	// or an unusable answer.
	Judged, Calls, Failed int
	// Links counts the links stored by type; Unrelated the pairs found
	// unrelated.
	Links     map[string]int
	Unrelated int
	// Truncated is true when a bound left pairs unjudged; PairsLeft is how
	// many.
	Truncated bool
	PairsLeft int
	// Model is the model whose vectors ranked the candidates.
	Model    string
	Duration time.Duration
}

// ErrNoModel is returned when the run has no embedder or no LLM.
var ErrNoModel = errors.New("claim link: no embedding model or language model")

// Link judges the pairs of the claims of obj with claims of other
// objects, up to the bounds of cfg, and stores the links and the unrelated
// markers batch by batch: a run cut short keeps what it judged, and the
// next run judges the rest.
func Link(ctx context.Context, deps Deps, cfg Config, obj *storage.KnowledgeObject) (Result, error) {
	cfg = cfg.withDefaults()
	start := time.Now()
	res := Result{Links: map[string]int{}}
	defer func() { res.Duration = time.Since(start) }()
	claims := obj.Claims()
	res.Claims = len(claims)
	if len(claims) == 0 {
		return res, nil
	}
	if deps.Embedder == nil || deps.LLM == nil || deps.Source == nil {
		return res, ErrNoModel
	}
	model, err := deps.Embedder.Model(ctx)
	if err != nil {
		return res, fmt.Errorf("claim link: embedding model: %w", err)
	}
	res.Model = model
	pairs, skipped, err := candidatePairs(ctx, deps, cfg, claims)
	if err != nil {
		return res, err
	}
	res.Candidates, res.Skipped = len(pairs)+skipped, skipped

	limit := min(cfg.MaxPairs, cfg.MaxCalls*cfg.Batch)
	if len(pairs) > limit {
		res.Truncated, res.PairsLeft = true, len(pairs)-limit
		pairs = pairs[:limit]
	}
	err = judge(ctx, deps, cfg, obj, pairs, &res)
	return res, err
}

// candidatePairs finds, for every claim, the claims worth judging against
// it, and returns the pairs not yet judged, most alike first, plus how
// many were already judged.
func candidatePairs(ctx context.Context, deps Deps, cfg Config, claims []storage.Claim) ([]Pair, int, error) {
	vecs := map[string][]float32{}
	embed := func(key, text string) ([]float32, error) {
		if v, ok := vecs[key]; ok {
			return v, nil
		}
		v, err := deps.Embedder.Embed(ctx, text)
		if err != nil {
			return nil, fmt.Errorf("embed claim %s: %w", key, err)
		}
		vecs[key] = v
		return v, nil
	}
	// pairCosine is the cosine of the two propositions; with QuoteCosine,
	// the higher of that and the cosine of the two quotes.
	pairCosine := func(c, o storage.Claim) (float64, error) {
		cv, err := embed(c.ID, c.Proposition)
		if err != nil {
			return 0, err
		}
		ov, err := embed(o.ID, o.Proposition)
		if err != nil {
			return 0, err
		}
		cos := cosine(cv, ov)
		if !cfg.QuoteCosine || c.Quote == "" || o.Quote == "" {
			return cos, nil
		}
		cq, err := embed(c.ID+"\x00quote", clip(c.Quote, maxQuoteRunes))
		if err != nil {
			return 0, err
		}
		oq, err := embed(o.ID+"\x00quote", clip(o.Quote, maxQuoteRunes))
		if err != nil {
			return 0, err
		}
		return max(cos, cosine(cq, oq)), nil
	}
	var all []Pair
	seen := map[string]bool{}
	skipped := 0
	for _, c := range claims {
		cands, err := deps.Source.Candidates(ctx, c, cfg.Pool)
		if err != nil {
			return nil, 0, fmt.Errorf("claim link: candidates of %s: %w", c.ID, err)
		}
		judged, err := deps.Source.Judged(ctx, c.ID)
		if err != nil {
			return nil, 0, fmt.Errorf("claim link: judged pairs of %s: %w", c.ID, err)
		}
		var ranked []Pair
		for _, o := range cands {
			if o.ObjectID == c.ObjectID || o.ID == c.ID {
				continue
			}
			if cfg.CrossLanguageOnly && !crossLanguage(c, o) {
				continue
			}
			cos, err := pairCosine(c, o)
			if err != nil {
				return nil, 0, err
			}
			if p, ok := admit(cfg, c, o, cos); ok {
				ranked = append(ranked, p)
			}
		}
		// pairs the vectors admit come first, then the structural ones,
		// each most alike first: top_k keeps the surest pairs.
		slices.SortStableFunc(ranked, byBasisThenCosine)
		if len(ranked) > cfg.TopK {
			ranked = ranked[:cfg.TopK]
		}
		for _, p := range ranked {
			key := PairKey(p.A.ID, p.B.ID)
			if seen[key] {
				continue
			}
			seen[key] = true
			if judged[p.B.ID] {
				skipped++
				continue
			}
			all = append(all, p)
		}
	}
	slices.SortStableFunc(all, byBasisThenCosine)
	return all, skipped, nil
}

// byBasisThenCosine orders pairs the vectors admit before the structural
// ones, each group most alike first.
func byBasisThenCosine(x, y Pair) int {
	if tx, ty := x.Basis == BasisStructure, y.Basis == BasisStructure; tx != ty {
		if tx {
			return 1
		}
		return -1
	}
	return cmp.Compare(y.Cosine, x.Cosine)
}

// maxQuoteRunes bounds the quote text embedded for a quote cosine.
const maxQuoteRunes = 400

// Admit decides whether two claims whose vectors have the cosine cos are
// worth judging under cfg: the cosine reaches min_cosine, or it is over
// the structural floor and the claims state different values of one
// measurement. The pair says which.
func Admit(cfg Config, a, b storage.Claim, cos float64) (Pair, bool) {
	return admit(cfg.withDefaults(), a, b, cos)
}

func admit(cfg Config, a, b storage.Claim, cos float64) (Pair, bool) {
	p := Pair{A: a, B: b, Cosine: cos, Basis: BasisCosine}
	if cos >= cfg.MinCosine {
		return p, true
	}
	if cfg.StructureMinCosine >= cfg.MinCosine || cos < cfg.StructureMinCosine {
		return p, false
	}
	if shared := SharedMeasures(a, b); len(shared) > 0 {
		p.Basis, p.Shared = BasisStructure, shared
		return p, true
	}
	return p, false
}

// crossLanguage reports whether two claims are known to be in different
// languages: a claim of unknown language is not.
func crossLanguage(a, b storage.Claim) bool {
	known := func(l string) bool { return l != "" && l != "und" && l != "unknown" }
	return known(a.Lang) && known(b.Lang) && a.Lang != b.Lang
}

// PairKey names an unordered pair of claim IDs.
func PairKey(a, b string) string {
	if b < a {
		a, b = b, a
	}
	return a + "\x00" + b
}

func cosine(a, b []float32) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// maxFailedCalls is how many calls in a row may fail before a run stops.
const maxFailedCalls = 2

// judge sends the pairs to the model in batches and stores each batch's
// verdicts before the next call.
func judge(ctx context.Context, deps Deps, cfg Config, obj *storage.KnowledgeObject, pairs []Pair, res *Result) error {
	now := time.Now
	if deps.Now != nil {
		now = deps.Now
	}
	failedInRow := 0
	var lastErr error
	for i := 0; i < len(pairs); i += cfg.Batch {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := pairs[i:min(i+cfg.Batch, len(pairs))]
		res.Calls++
		verdicts, err := callModel(ctx, deps.LLM, cfg.CallTimeout, batch)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			res.Failed += len(batch)
			lastErr = err
			if failedInRow++; failedInRow >= maxFailedCalls {
				res.Failed += len(pairs) - i - len(batch)
				return fmt.Errorf("claim link: %d model calls in a row failed: %w", failedInRow, lastErr)
			}
			continue
		}
		failedInRow = 0
		var edges []*storage.Edge
		for j, v := range verdicts {
			if v == nil {
				res.Failed++
				continue
			}
			res.Judged++
			es := edgesFor(batch[j], *v, obj.ID, deps, now())
			if len(es) == 0 {
				continue
			}
			if es[0].EdgeType == EdgeJudged {
				res.Unrelated++
			} else {
				res.Links[es[0].EdgeType]++
			}
			edges = append(edges, es...)
		}
		if err := deps.Source.Save(ctx, edges); err != nil {
			return fmt.Errorf("claim link: store links: %w", err)
		}
	}
	if res.Failed > 0 && lastErr == nil {
		lastErr = errors.New("the model left pairs unanswered")
	}
	if res.Failed > 0 {
		return fmt.Errorf("claim link: %d pair(s) not judged: %w", res.Failed, lastErr)
	}
	return nil
}

// callModel asks the model about one batch under its own deadline: a
// model that does not stop writing is cut off by the clock, since not
// every provider honours a token cap.
func callModel(ctx context.Context, llm Generator, timeout time.Duration, batch []Pair) ([]*Verdict, error) {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	reply, err := llm.Generate(callCtx, Prompt(batch))
	if err != nil {
		return nil, err
	}
	return ParseVerdicts(reply, len(batch))
}

// numberDiff compares the figures of the two claims' quotes, the text
// the object holds; a claim without a quote is compared by proposition.
func numberDiff(a, b storage.Claim) (bool, []string, []string) {
	return numnorm.Differ(textOf(a), textOf(b))
}

func textOf(c storage.Claim) string {
	if c.Quote != "" {
		return c.Quote
	}
	return c.Proposition
}

// Decide turns the model's verdict on a pair into the relation to store,
// by the rules code keeps: supersedes needs two as_of dates strictly
// ordered, else it is contradicts with order_unknown; two statements of
// the same fact whose figures differ are contradicts. newer is the claim
// that replaces the other, set for supersedes only.
func Decide(p Pair, v Verdict) (rel Relation, newer, older *storage.Claim, flags map[string]any) {
	flags = map[string]any{}
	rel = v.Relation
	if differs, _, _ := numberDiff(p.A, p.B); differs {
		flags[MetaNumberMismatch] = true
		if rel == RelDuplicates {
			rel = RelContradicts
			flags[MetaVerdict] = string(RelDuplicates)
		}
	}
	if rel == RelSupersedes {
		dir, ok := Order(p.A.AsOf, p.B.AsOf)
		// A date that is only the time the object was captured says when
		// the system saw the statement, not when it held.
		ok = ok && p.A.AsOfBasis != storage.ClaimBasisCapture && p.B.AsOfBasis != storage.ClaimBasisCapture
		switch {
		case !ok:
			rel = RelContradicts
			flags[MetaOrderUnknown] = true
			flags[MetaVerdict] = string(RelSupersedes)
		case dir > 0:
			newer, older = &p.B, &p.A
		default:
			newer, older = &p.A, &p.B
		}
	}
	return rel, newer, older, flags
}

// edgesFor builds the edges one verdict stores: a link and, for a type
// with an inverse, the inverse; or the judged marker for an unrelated pair.
func edgesFor(p Pair, v Verdict, forObject string, deps Deps, at time.Time) []*storage.Edge {
	rel, newer, older, flags := Decide(p, v)
	from, to := p.A, p.B
	typ := string(rel)
	switch {
	case rel == RelUnrelated:
		typ = EdgeJudged
	case newer != nil:
		from, to = *newer, *older
	case to.ID < from.ID:
		from, to = to, from
	}
	meta := map[string]any{
		MetaDetectedBy: DetectedBy,
		MetaModel:      deps.Model,
		MetaConfidence: v.Confidence,
		MetaDetectedAt: at.UTC().Format(time.RFC3339),
		MetaReason:     v.Reason,
		MetaLangs:      []string{from.Lang, to.Lang},
		MetaObjects:    []string{from.ObjectID, to.ObjectID},
		MetaKeys:       []string{from.StableKey, to.StableKey},
		MetaJudgedFor:  forObject,
		MetaAdmittedBy: admittedBy(p),
	}
	for k, val := range flags {
		meta[k] = val
	}
	edge := func(f, t storage.Claim, typ string) *storage.Edge {
		m := make(map[string]any, len(meta))
		for k, val := range meta {
			m[k] = val
		}
		m[MetaLangs] = []string{f.Lang, t.Lang}
		m[MetaObjects] = []string{f.ObjectID, t.ObjectID}
		m[MetaKeys] = []string{f.StableKey, t.StableKey}
		return &storage.Edge{
			ID: uuid.NewString(), FromType: storage.NodeTypeClaim, FromID: f.ID,
			ToType: storage.NodeTypeClaim, ToID: t.ID, EdgeType: typ,
			Weight: v.Confidence, Metadata: m, CreatedAt: at.UTC().Truncate(time.Second),
		}
	}
	out := []*storage.Edge{edge(from, to, typ)}
	if typ == EdgeJudged {
		out[0].Metadata["verdict"] = string(RelUnrelated)
		return out
	}
	if lt := graph.LinkType(typ); !graph.IsSymmetric(lt) {
		inv, _ := graph.InverseLinkType(lt)
		out = append(out, edge(to, from, string(inv)))
	}
	return out
}

// Describe is a one-line summary of a result.
func (r Result) Describe() string {
	var parts []string
	for _, t := range []string{"duplicates", "complements", "supersedes", "contradicts"} {
		if n := r.Links[t]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, t))
		}
	}
	links := "no links"
	if len(parts) > 0 {
		links = strings.Join(parts, ", ")
	}
	s := fmt.Sprintf("%d claims, %d pairs (%d already judged), %d model calls, %s, %d unrelated",
		r.Claims, r.Candidates, r.Skipped, r.Calls, links, r.Unrelated)
	if r.Truncated {
		s += fmt.Sprintf("; link_truncated: %d pairs left", r.PairsLeft)
	}
	return s
}
