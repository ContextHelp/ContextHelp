package rederive

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// Step names the knowledge steps go by in a pipeline's plan.
const (
	stepClaimExtractor  = "claim_extractor"
	stepEntityExtractor = "entity_extractor"
)

// Defaults of the claim linker's bounds (knowledge.claims.link.max_pairs
// and max_calls) the preview uses when the configuration leaves them 0.
const (
	defaultLinkMaxPairs = 120
	defaultLinkMaxCalls = 12
)

// maxStaleEntities bounds the stale entities a result lists; the count
// is always whole.
const maxStaleEntities = 200

// Knowledge is what follows a re-derive (ADR-087 section 6): the claims
// of each re-derived object are linked to the claims of the others, then
// the entity merge pass runs once over the entities the batch named, and
// the entities the re-derive left with no mention are reported. Nothing
// here touches an original: it reads stored objects and writes links,
// edges, merges and the claims_linked mark.
//
// A Knowledge needs no model to be built: a model that is missing or not
// local only makes the step do less and say why (the claim linker and
// the merge pass never ask a hosted model).
type Knowledge struct {
	Objects  storage.ObjectStore
	Entities storage.EntityStore
	// Link links the claims of one object in the run, and says whether it
	// did (false: no local model, with notes). Nil when a worker links
	// them: the service queues a claim_link job for each re-derived
	// object, so the run only counts them.
	Link func(ctx context.Context, id string) (linked bool, notes []string, err error)
	// Merge runs the semantic entity merge pass over every namespace, or
	// plans it. Nil: no merge pass.
	Merge func(ctx context.Context, dryRun bool) (entitymerge.Report, error)
	// LinkConfig bounds the claim linker: the preview multiplies it.
	LinkConfig config.ClaimLinkConfig
	// QueueDepth counts the claim-link jobs waiting or running in the
	// queue, for a run that leaves linking to workers; nil when none does.
	QueueDepth func(ctx context.Context) (int, error)
}

// LinkPlan is the preview of the knowledge steps: what a run would add
// to the re-derive, without calling a model or writing a row. The object
// counts are exact (they are the run's); the pair and call counts are
// upper bounds, since the claims an object holds are not known before it
// is re-derived.
type LinkPlan struct {
	// ObjectsWithoutClaims are the selected stale objects whose pipeline
	// runs claim_extractor: they gain claims.
	ObjectsWithoutClaims int `json:"objects_without_claims"`
	// Backlog counts objects that hold claims no linker run completed.
	Backlog int `json:"backlog"`
	// Entities counts the canonical entities; EntitiesWithoutNames the
	// ones no document gave a name to yet (only a title, alias or slug
	// label): the re-derive names them.
	Entities             int `json:"entities"`
	EntitiesWithoutNames int `json:"entities_without_names"`
	// EntityPairs, EntityEmbeddings and EntityModelCalls are the merge
	// pass's own plan over the entities as they are now.
	EntityPairs      int `json:"entity_pairs"`
	EntityEmbeddings int `json:"entity_embeddings"`
	EntityModelCalls int `json:"entity_model_calls"`
	// ExtractionCalls bounds the calls of the knowledge steps of the
	// re-derive itself (claim windows, one entity call per object), on
	// top of the calls the rest of the pipeline already makes.
	ExtractionCalls int `json:"extraction_calls"`
	// ClaimPairs and ClaimLinkCalls bound the claim linker: per object,
	// at most max_pairs pairs judged in at most max_calls calls.
	ClaimPairs     int `json:"claim_pairs_max"`
	ClaimLinkCalls int `json:"claim_link_calls_max"`
	// Notes say what the preview could not count.
	Notes []string `json:"notes,omitempty"`
}

// StaleEntity is an entity a re-derive left with no mention: the object
// that named it is now filed under another namespace. It is reported for
// the operator and never merged (a merge does not cross namespaces).
type StaleEntity struct {
	Slug string `json:"slug"`
	// ReplacedBy are the entities of other namespaces that carry the same
	// name, the ones the re-derived objects mention now.
	ReplacedBy []string `json:"replaced_by,omitempty"`
}

// KnowledgeResult is what the knowledge steps did in a run.
type KnowledgeResult struct {
	// WithClaims counts the re-derived objects that hold claims.
	WithClaims int `json:"with_claims"`
	// Linked were linked in the run; Queued were left to the daemon's
	// workers; Failed errored (they stay unlinked for the next run).
	Linked int `json:"linked"`
	Queued int `json:"queued"`
	Failed int `json:"failed"`
	// Backlog counts the objects of earlier runs the run linked too.
	Backlog int `json:"backlog,omitempty"`
	// Merge is the entity merge pass, absent when none ran.
	Merge *upgrade.KnowledgeMerge `json:"merge,omitempty"`
	// StaleEntities counts the entities left with no mention; Stale
	// lists up to 200 of them.
	StaleEntities int           `json:"stale_entities,omitempty"`
	Stale         []StaleEntity `json:"stale,omitempty"`
	Notes         []string      `json:"notes,omitempty"`
}

// linked reports whether an object's claim-link run completed or was cut
// by a bound: either way a rerun adds nothing the bounds allow.
func linked(o *storage.KnowledgeObject) bool {
	if done, _ := o.Metadata[storage.MetaClaimsLinked].(bool); done {
		return true
	}
	cut, _ := o.Metadata[storage.MetaLinkTruncated].(bool)
	return cut
}

// backlog pages through the active objects and calls fn with each one
// that holds claims no completed linker run covers. fn false stops.
func (k *Knowledge) backlog(ctx context.Context, batch int, fn func(*storage.KnowledgeObject) (bool, error)) error {
	for off := 0; ; off += batch {
		page, _, err := k.Objects.List(ctx, storage.ObjectFilter{Limit: batch, Offset: off, Sort: "created_at", Dir: "asc"})
		if err != nil {
			return fmt.Errorf("list objects: %w", err)
		}
		for _, o := range page {
			if len(o.Claims()) == 0 || linked(o) {
				continue
			}
			if more, err := fn(o); err != nil || !more {
				return err
			}
		}
		if len(page) < batch {
			return nil
		}
	}
}

// entityNames counts the canonical entities and those no document named.
func (k *Knowledge) entityNames(ctx context.Context) (total, unnamed int, err error) {
	ents, err := k.Entities.List(ctx, storage.EntityFilter{CanonicalOnly: true})
	if err != nil {
		return 0, 0, fmt.Errorf("list entities: %w", err)
	}
	labels, err := k.Entities.ListLabels(ctx, storage.LabelFilter{})
	if err != nil {
		return 0, 0, fmt.Errorf("list labels: %w", err)
	}
	named := map[string]bool{}
	for _, l := range labels {
		if l.SourceObjectID != "" {
			named[l.Canonical] = true
			named[l.EntitySlug] = true
		}
	}
	for _, e := range ents {
		if !named[e.Slug] {
			unnamed++
		}
	}
	return len(ents), unnamed, nil
}

// claimWindows is how many windows of text claim_extractor reads.
func claimWindows(text string) int {
	n := len([]rune(text))
	w := (n + steps.DefaultClaimWindowChars - 1) / steps.DefaultClaimWindowChars
	return min(max(w, 1), steps.DefaultClaimMaxWindows)
}

// planLinks fills the preview: the per-object counts come from the plan
// scan (lp already holds them), the rest is read here.
func (j *Job) planLinks(ctx context.Context, lp *LinkPlan, langOK func(context.Context, string) (bool, error)) error {
	k := j.Knowledge
	maxPairs, maxCalls := k.LinkConfig.MaxPairs, k.LinkConfig.MaxCalls
	if maxPairs <= 0 {
		maxPairs = defaultLinkMaxPairs
	}
	if maxCalls <= 0 {
		maxCalls = defaultLinkMaxCalls
	}
	err := k.backlog(ctx, j.batchSize(), func(o *storage.KnowledgeObject) (bool, error) {
		ok, err := langOK(ctx, o.ID)
		if err != nil {
			return false, err
		}
		if ok {
			lp.Backlog++
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	if lp.Entities, lp.EntitiesWithoutNames, err = k.entityNames(ctx); err != nil {
		return err
	}
	if k.Merge != nil {
		rep, err := k.Merge(ctx, true)
		if err != nil {
			return fmt.Errorf("plan entity merge: %w", err)
		}
		lp.EntityPairs, lp.EntityEmbeddings, lp.EntityModelCalls = rep.Pairs, rep.Embeddings, rep.ModelCalls
		lp.Notes = append(lp.Notes, rep.Notes...)
	}
	n := lp.ObjectsWithoutClaims + lp.Backlog
	lp.ClaimPairs, lp.ClaimLinkCalls = n*maxPairs, n*maxCalls
	return nil
}

func (j *Job) batchSize() int {
	if j.Batch > 0 {
		return j.Batch
	}
	return defaultBatch
}

// mentionSlugs are the entities an object mentions.
func mentionSlugs(o *storage.KnowledgeObject) []string {
	var out []string
	for _, u := range o.Mentions {
		if s := storage.MentionSlug(u); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// before is called ahead of an object's re-derive: it keeps the entities
// the object mentions, to tell afterwards which it no longer does.
func (x *run) before(ctx context.Context, id string) []string {
	if x.Knowledge == nil {
		return nil
	}
	o, err := x.Knowledge.Objects.Get(ctx, id)
	if err != nil {
		return nil
	}
	return mentionSlugs(o)
}

// afterObject links the claims of a re-derived object and notes the
// entities it dropped. A failure here never fails the re-derive: the
// object is current, and the next run's sweep finds it unlinked.
func (x *run) afterObject(ctx context.Context, id string, was []string) {
	k := x.Knowledge
	if k == nil {
		return
	}
	o, err := k.Objects.Get(ctx, id)
	if err != nil {
		return
	}
	now := mentionSlugs(o)
	for _, s := range was {
		if !slices.Contains(now, s) {
			x.dropped[s] = true
		}
	}
	if len(o.Claims()) == 0 {
		return
	}
	x.kn.WithClaims++
	x.handled[id] = true
	if k.Link == nil {
		x.kn.Queued++
		x.publishKnowledge()
		return
	}
	x.linkOne(ctx, id)
	x.publishKnowledge()
}

// linkOne runs the claim linker on one object, counting the outcome. A
// run whose first object finds no local model stops trying: the others
// would say the same, and the sweep of a later run takes them.
func (x *run) linkOne(ctx context.Context, id string) {
	if x.noLinkModel {
		return
	}
	ok, notes, err := x.Knowledge.Link(ctx, id)
	switch {
	case err != nil && ctx.Err() != nil:
		// Cut off, not failed: unlinked, the next run's sweep takes it.
	case err != nil:
		x.kn.Failed++
		slog.Warn("rederive: claim link failed; the object stays unlinked", "object", id, "err", detail(err.Error()))
	case !ok:
		x.noLinkModel = true
		x.kn.Notes = appendNew(x.kn.Notes, notes...)
	default:
		x.kn.Linked++
	}
}

func appendNew(dst []string, add ...string) []string {
	for _, a := range add {
		if !slices.Contains(dst, a) {
			dst = append(dst, a)
		}
	}
	return dst
}

// knowledgeEnd runs what follows the objects: the sweep of objects an
// earlier run left unlinked (a run that only queues leaves them to the
// workers' queue, which survives a restart), the entity merge pass once
// for the batch, and the report of the entities left with no mention.
// complete is false for a run that stopped early: the merge pass waits
// for the run that finishes the batch.
func (x *run) knowledgeEnd(ctx context.Context, complete bool) {
	k := x.Knowledge
	if k == nil {
		return
	}
	if complete && k.Link != nil {
		x.sweep(ctx)
	}
	if complete && ctx.Err() == nil && k.Merge != nil && x.res.Processed > 0 {
		x.mergePass(ctx)
	}
	x.reportStale(ctx)
	x.res.Knowledge = &x.kn
	x.publishKnowledge()
}

// sweep links the objects that hold claims and were not linked in this
// run: the ones an earlier run re-derived and was cut off before linking.
func (x *run) sweep(ctx context.Context) {
	if x.noLinkModel {
		return
	}
	k := x.Knowledge
	err := k.backlog(ctx, x.batch(), func(o *storage.KnowledgeObject) (bool, error) {
		if x.handled[o.ID] {
			return true, nil
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		ok, err := x.keepsLanguage(ctx, o.ID)
		if err != nil {
			// A text that cannot be read (the object is gone) is skipped; it
			// is no reason to stop linking the others.
			slog.Debug("rederive: claim link backlog: object skipped", "object", o.ID, "err", err)
			return true, nil //nolint:nilerr // skipping one unreadable object is the intent
		}
		if !ok {
			return true, nil
		}
		x.handled[o.ID] = true
		before := x.kn.Linked
		x.linkOne(ctx, o.ID)
		x.kn.Backlog += x.kn.Linked - before
		x.publishKnowledge()
		return !x.noLinkModel, nil
	})
	if err != nil && ctx.Err() == nil {
		slog.Warn("rederive: claim link backlog not read", "err", err)
	}
}

func (x *run) mergePass(ctx context.Context) {
	rep, err := x.Knowledge.Merge(ctx, false)
	if err != nil {
		x.kn.Notes = appendNew(x.kn.Notes, "entity merge pass failed: "+detail(err.Error()))
		slog.Warn("rederive: entity merge pass failed", "err", err)
		return
	}
	x.kn.Merge = &upgrade.KnowledgeMerge{
		Merged: rep.Merged, Pending: rep.Pending, Distinct: rep.Distinct,
		ModelCalls: rep.ModelCalls, Notes: rep.Notes,
	}
}

// reportStale finds the entities this run's objects dropped that no
// object mentions any more, with the entities of other namespaces that
// carry the same name. The operator decides: the namespace gate is a
// rule of the merge, not something a re-derive may override.
func (x *run) reportStale(ctx context.Context) {
	k := x.Knowledge
	slugs := make([]string, 0, len(x.dropped))
	for s := range x.dropped {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	for _, slug := range slugs {
		e, err := k.Entities.Get(ctx, slug)
		if err != nil || e.MergedInto != "" {
			continue
		}
		if _, n, err := k.Objects.List(ctx, storage.ObjectFilter{Mention: "ctxt://entity/" + slug, Limit: 1}); err != nil || n > 0 {
			continue
		}
		x.kn.StaleEntities++
		if len(x.kn.Stale) < maxStaleEntities {
			x.kn.Stale = append(x.kn.Stale, StaleEntity{Slug: slug, ReplacedBy: k.sameNameElsewhere(ctx, e)})
		}
	}
}

// sameNameElsewhere lists the canonical entities of other namespaces that
// carry a label with the same match key as one of e's.
func (k *Knowledge) sameNameElsewhere(ctx context.Context, e *storage.Entity) []string {
	norms := map[string]bool{entitylabel.Norm(e.Title): true}
	labels, err := k.Entities.Labels(ctx, e.Slug)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	for _, l := range labels {
		norms[l.Norm] = true
	}
	var out []string
	for norm := range norms {
		if norm == "" {
			continue
		}
		found, err := k.Entities.ListLabels(ctx, storage.LabelFilter{Norm: norm})
		if err != nil {
			continue
		}
		for _, l := range found {
			c := l.Canonical
			if c == "" {
				c = l.EntitySlug
			}
			if l.Namespace != e.Namespace && c != e.Slug && !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	slices.Sort(out)
	return out
}

// publishKnowledge shows the knowledge steps in the upgrade status, for
// a status that takes it.
func (x *run) publishKnowledge() {
	p, ok := x.Progress.(interface{ SetKnowledge(upgrade.Knowledge) error })
	if !ok || x.Knowledge == nil {
		return
	}
	pending := 0
	switch {
	case x.Knowledge.Link != nil:
		pending = max(0, x.kn.WithClaims-x.kn.Linked-x.kn.Failed+x.kn.Backlog)
	case x.Knowledge.QueueDepth != nil:
		pending, _ = x.Knowledge.QueueDepth(context.Background())
	}
	k := upgrade.Knowledge{
		Links: upgrade.KnowledgeLinks{
			Queued: x.kn.Queued, Linked: x.kn.Linked, Pending: pending, Failed: x.kn.Failed, Notes: x.kn.Notes,
		},
		Merge: x.kn.Merge, StaleEntities: x.kn.StaleEntities,
	}
	if k.Links.Queued+k.Links.Linked+k.Links.Pending+k.Links.Failed == 0 && k.Merge == nil &&
		k.StaleEntities == 0 && len(k.Links.Notes) == 0 {
		// Nothing happened: keep what an earlier run left in the status.
		return
	}
	_ = p.SetKnowledge(k)
}
