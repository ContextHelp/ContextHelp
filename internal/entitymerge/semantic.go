package entitymerge

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Starting thresholds of the semantic stages (ADR-087 section 2),
// configuration keys knowledge.entities.merge.*. They are starting
// values: the consolidation eval fixes the shipped ones.
const (
	// DefaultAutoThreshold is the cosine at or above which a vector
	// match is strong enough to merge on its own evidence plus a
	// corroboration signal and a verdict.
	DefaultAutoThreshold = 0.90
	// DefaultReviewThreshold is the cosine at or above which two
	// entities are a candidate at all.
	DefaultReviewThreshold = 0.80
	// DefaultJaroWinkler is the Jaro-Winkler score of two match keys at
	// or above which they are a lexical candidate.
	DefaultJaroWinkler = 0.92
	// DefaultBatch is how many pairs one adjudication call carries.
	DefaultBatch = 8
	// maxLabelsPerEntity bounds the labels embedded for one entity.
	maxLabelsPerEntity = 6
)

// Config holds the thresholds of the semantic stages.
type Config struct {
	AutoThreshold   float64
	ReviewThreshold float64
	JaroWinkler     float64
	Batch           int
}

// DefaultConfig returns the starting thresholds.
func DefaultConfig() Config {
	return Config{DefaultAutoThreshold, DefaultReviewThreshold, DefaultJaroWinkler, DefaultBatch}
}

func (c Config) withDefaults() Config {
	d := DefaultConfig()
	if c.AutoThreshold <= 0 {
		c.AutoThreshold = d.AutoThreshold
	}
	if c.ReviewThreshold <= 0 {
		c.ReviewThreshold = d.ReviewThreshold
	}
	if c.JaroWinkler <= 0 {
		c.JaroWinkler = d.JaroWinkler
	}
	if c.Batch <= 0 {
		c.Batch = d.Batch
	}
	return c
}

// Validate reports a threshold set that cannot work: values outside
// (0, 1], or a review threshold above the auto one.
func (c Config) Validate() error {
	for name, v := range map[string]float64{"auto_threshold": c.AutoThreshold, "review_threshold": c.ReviewThreshold, "jaro_winkler": c.JaroWinkler} {
		if v < 0 || v > 1 {
			return fmt.Errorf("%s %.2f: want a value in [0, 1]", name, v)
		}
	}
	if c.withDefaults().ReviewThreshold > c.withDefaults().AutoThreshold {
		return fmt.Errorf("review_threshold %.2f is above auto_threshold %.2f", c.ReviewThreshold, c.AutoThreshold)
	}
	return nil
}

// Verdict is a model's answer for one pair.
type Verdict string

// The three answers of the adjudication.
const (
	VerdictSame      Verdict = "same"
	VerdictDifferent Verdict = "different"
	VerdictUnsure    Verdict = "unsure"
)

// Signal names a corroboration signal (ADR-087 stage 2). A pair's
// signals are independent: each kind counts once.
type Signal string

// The corroboration signals.
const (
	// SignalCoMentioned: the two entities are mentioned alongside a
	// third entity the objects of both name.
	SignalCoMentioned Signal = "co_mentioned"
	// SignalSameAs: they share an external identifier (same_as, the
	// registry URL).
	SignalSameAs Signal = "same_as"
	// SignalSharedFigures: the passages that carry their labels share a
	// date or a number.
	SignalSharedFigures Signal = "shared_figures"
	// SignalSameThread: objects of one session or thread carry both.
	SignalSameThread Signal = "same_thread"
)

// Embedder turns a label description into a vector. Model names the
// vector space (ADR-071's model ID) the vectors belong to, or says why
// there is none: vectors of another model are never compared.
type Embedder interface {
	Model(ctx context.Context) (string, error)
	Embed(ctx context.Context, text string) ([]float32, error)
}

// Side is one entity of a pair as the model sees it.
type Side struct {
	Label string `json:"label"`
	// Language is the language the entity was named in; empty when unknown.
	Language string `json:"language,omitempty"`
	// Contexts are short passages of the objects that name it.
	Contexts []string `json:"contexts,omitempty"`
}

// Brief is one pair put to the model.
type Brief struct {
	Namespace string `json:"namespace"`
	A         Side   `json:"a"`
	B         Side   `json:"b"`
}

// Adjudicator asks a model whether the two sides of each brief are the
// same thing. It returns one verdict per brief, in order.
type Adjudicator interface {
	Adjudicate(ctx context.Context, briefs []Brief) ([]Verdict, error)
}

// Context is a passage of an object that carries a label of an entity.
type Context struct {
	// Norm is the match key of the label the passage carries.
	Norm     string
	Sentence string
	// Lang is the language of the object, "" when unknown.
	Lang string
}

// Profile is what the objects and the record of one canonical entity
// say about it: the evidence the stages read.
type Profile struct {
	Contexts []Context
	// CoMentioned are the canonical entities named by the same objects.
	CoMentioned []string
	// Figures are the dates and numbers of the passages.
	Figures []string
	// Threads are the sessions and threads of the objects.
	Threads []string
	// Langs are the languages the entity was named in.
	Langs []string
}

// Evidence builds the Profile of a canonical entity from stored data.
type Evidence interface {
	Profile(ctx context.Context, e *storage.Entity, labels []storage.EntityLabel) (Profile, error)
}

// Deps is what a pass reads and writes. Embedder and Adjudicator may be
// nil: without an embedder only lexical candidates are found, without an
// adjudicator every pair that needs a verdict stays pending.
type Deps struct {
	Store       storage.EntityStore
	Evidence    Evidence
	Embedder    Embedder
	Adjudicator Adjudicator
	// Now stamps nothing today; it is kept so a pass can be replayed.
	Now func() time.Time
}

// Options select what one pass does.
type Options struct {
	// Namespace limits the pass to one namespace; empty is every one.
	Namespace string
	// DryRun plans: no model is called, nothing is stored or merged.
	// Vectors already cached count; the rest are reported as to embed.
	DryRun bool
}

// Plan is what a pass needs to do its work: filled in on a dry run, and
// reported after a real one.
type Plan struct {
	// Entities is how many canonical entities the pass looked at.
	Entities int `json:"entities"`
	// Pairs is how many candidate pairs the stages found.
	Pairs int `json:"pairs"`
	// Embeddings is how many label descriptions had no cached vector.
	Embeddings int `json:"embeddings"`
	// ModelCalls is how many adjudication calls the pairs need.
	ModelCalls int `json:"model_calls"`
}

// Report is what a pass found and did.
type Report struct {
	Plan
	DryRun bool `json:"dry_run,omitempty"`
	// Pairs are the candidates with their outcome: merged, pending
	// (the review queue) or distinct.
	Candidates []storage.MergeCandidate `json:"candidates"`
	Merged     int                      `json:"merged"`
	Pending    int                      `json:"pending"`
	Distinct   int                      `json:"distinct"`
	// Notes say what the pass could not do (no embedder, no adjudicator,
	// a model that failed).
	Notes []string `json:"notes,omitempty"`
}

// cand is a pair under evaluation.
type cand struct {
	storage.MergeCandidate
	a, b *storage.Entity
	// order ranks candidates: the strongest evidence first.
	score float64
}

type entityInfo struct {
	e      *storage.Entity
	labels []storage.EntityLabel
	vecs   [][]float32
	prof   *Profile
}

// Run is the semantic merge pass (ADR-087 section 2, stages 1 to 3): it
// finds pairs of canonical entities of one namespace whose names look
// alike (a shared key the homonym guard held back, the same consonant
// skeleton, a Jaro-Winkler score, a cosine of label vectors), counts
// their independent corroboration signals, asks the model to confirm
// the pairs that could merge, and merges those that pass every gate:
//
//	(cosine at or above the auto threshold OR a lexical match)
//	AND corroboration (two signals for a cross-language pair of people)
//	AND the verdict "same"
//
// A verdict "different" closes the pair as distinct (never proposed
// again); anything else leaves it pending in the review queue. A model
// can confirm a pair the stages found, never invent one.
func Run(ctx context.Context, d Deps, cfg Config, opt Options) (Report, error) {
	cfg = cfg.withDefaults()
	rep := Report{DryRun: opt.DryRun, Candidates: []storage.MergeCandidate{}}
	st, err := load(ctx, d.Store, opt.Namespace)
	if err != nil {
		return rep, err
	}
	rep.Entities = len(st.info)
	if err := st.embed(ctx, d, opt.DryRun, &rep); err != nil {
		return rep, err
	}
	cands := st.generate(cfg)
	rep.Pairs = len(cands)
	if err := st.corroborate(ctx, d, cands); err != nil {
		return rep, err
	}
	toAsk := st.screen(cfg, cands)
	rep.ModelCalls = (len(toAsk) + cfg.Batch - 1) / cfg.Batch
	switch {
	case len(toAsk) == 0:
	case opt.DryRun:
		for _, c := range toAsk {
			c.Reason = "dry run: no model was asked"
		}
	case d.Adjudicator == nil:
		rep.Notes = append(rep.Notes, "no model available to confirm pairs: they stay pending")
		for _, c := range toAsk {
			c.Reason = "no model available"
		}
	default:
		st.adjudicate(ctx, d.Adjudicator, cfg, toAsk, &rep)
	}
	for _, c := range cands {
		decide(c)
	}
	slices.SortFunc(cands, func(x, y *cand) int {
		return cmp.Or(cmp.Compare(y.score, x.score), cmp.Compare(x.Winner, y.Winner), cmp.Compare(x.Loser, y.Loser))
	})
	if opt.DryRun {
		finish(&rep, cands)
		return rep, nil
	}
	if err := apply(ctx, d.Store, cands); err != nil {
		return rep, err
	}
	finish(&rep, cands)
	return rep, nil
}

// finish totals the outcome of the pairs into rep.
func finish(rep *Report, cands []*cand) {
	for _, c := range cands {
		rep.Candidates = append(rep.Candidates, c.MergeCandidate)
		switch c.Status {
		case storage.CandidateMerged:
			rep.Merged++
		case storage.CandidateDistinct:
			rep.Distinct++
		default:
			rep.Pending++
		}
	}
}

// Queue lists the stored candidates in status (every state when empty)
// in namespace (every namespace when empty). A pending pair whose
// entities are no longer both canonical (one was merged elsewhere
// since) is no longer a question and is left out.
func Queue(ctx context.Context, es storage.EntityStore, namespace string, status storage.CandidateStatus) ([]storage.MergeCandidate, error) {
	rows, err := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Namespace: namespace, Status: status})
	if err != nil {
		return nil, fmt.Errorf("entity candidates: %w", err)
	}
	ents, err := es.List(ctx, storage.EntityFilter{Namespace: namespace, CanonicalOnly: true})
	if err != nil {
		return nil, fmt.Errorf("entity candidates: %w", err)
	}
	canonical := make(map[string]bool, len(ents))
	for _, e := range ents {
		canonical[e.Slug] = true
	}
	out := make([]storage.MergeCandidate, 0, len(rows))
	for _, c := range rows {
		if c.Status == storage.CandidatePending && (!canonical[c.Loser] || !canonical[c.Winner]) {
			continue
		}
		out = append(out, c)
	}
	return out, nil
}
