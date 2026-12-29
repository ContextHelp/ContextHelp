package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	psteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// metaDuplicateOf names the object a re-derived object's new content
// hash collides with.
const (
	metaDuplicateOf         = "duplicate_of"
	metaDuplicateKind       = "duplicate_kind"
	metaDuplicateSimilarity = "duplicate_similarity"
	// duplicateKindHash marks a duplicate_of this package wrote: the
	// object's re-derived content hash is another object's. The dedup step
	// writes its own kind, which a reanalysis leaves alone.
	duplicateKindHash = "content_hash"
)

// reanalyzeDerivedMetadata are the metadata keys the content storage
// derives from where the content is kept, not from the content: a
// reanalysis starts without them so the write decides them afresh.
var reanalyzeDerivedMetadata = []string{"blob_key", psteps.MetaTextTruncated, MetaContentTruncated}

// stepTagSources are the Source values pipeline steps give the tags they
// emit: tagger ("auto", "llm"), ocr_extractor, github_repo_mapper and
// custom op steps. A new run replaces tags of these sources; a tag of any
// other source (user, manual, import, registry, none) is kept.
var stepTagSources = []string{"auto", "llm", "ocr", "github", "step"}

// refuseReanalyze reports why obj must not be re-run, or nil. An object no
// pipeline derived (an import, a raw or inbox capture) has nothing to re-run;
// an encrypted object holds ciphertext the steps would index as text; a held
// object may not be changed.
func (s *Service) refuseReanalyze(ctx context.Context, obj *storage.KnowledgeObject) error {
	if obj.Pipeline == "" {
		return fmt.Errorf("reanalyze: %w: object %q: never derived by a pipeline", upgrade.ErrCannotReanalyze, obj.ID)
	}
	if obj.Encrypted {
		return fmt.Errorf("reanalyze: %w: object %q is encrypted", upgrade.ErrCannotReanalyze, obj.ID)
	}
	// The hold is read unscoped: a restricted viewer that may write the
	// object (a keyed re-submission, JobScope) cannot read the owner-only
	// hold store, and must not get past a hold for it.
	if holds := s.store.Holds(); holds != nil {
		held, err := holds.IsHeld(ctx, obj.ID)
		if err != nil {
			return fmt.Errorf("reanalyze: check hold of %q: %w", obj.ID, err)
		}
		if held {
			return fmt.Errorf("reanalyze: %w: object %q: %w", upgrade.ErrCannotReanalyze, obj.ID, storage.ErrObjectHeld)
		}
	}
	return nil
}

// reanalyzeDraft is the draft a reanalysis runs the steps on: a full
// copy of the stored object. A derived field is cleared only when a step
// of the pipeline about to run declares it produces it; any other field is
// left exactly as stored. produced is that set (see producedFields). With
// fetches, a fetch step will run and the content and sub types start empty.
func reanalyzeDraft(obj *storage.KnowledgeObject, versionedName string, produced, ran map[string]bool, fetches bool) (*storage.KnowledgeObject, heldSet) {
	d := *obj
	if fetches {
		// The fresh response decides how it is routed and cleaned, not what
		// the previous one (or a person) said its type was.
		d.ContentType, d.Subtype = "", ""
	}
	d.Metadata = storageutil.CloneMetadata(obj.Metadata)
	for _, k := range reanalyzeDerivedMetadata {
		delete(d.Metadata, k)
	}
	if d.Metadata[metaDuplicateKind] == duplicateKindHash {
		delete(d.Metadata, metaDuplicateOf)
		delete(d.Metadata, metaDuplicateKind)
	}
	if produced["TextContent"] || produced["RawContent"] {
		d.TextContent = ""
	}
	if produced["Summaries"] {
		d.Summaries = nil
	}
	if produced["Sections"] {
		d.Sections = nil
	}
	if produced["Decisions"] {
		d.Decisions = nil
	}
	if produced["Tasks"] {
		d.Tasks = nil
	}
	var held heldSet
	d.Graph, held = reanalyzeGraph(obj, produced, ran)
	d.Tags = slices.Clone(obj.Tags)
	if produced["Tags"] {
		d.Tags = keptTags(obj.Tags)
	}
	d.Mentions = slices.Clone(obj.Mentions)
	if produced["Mentions"] {
		d.Mentions = keptMentions(obj)
	}
	d.Pipeline = versionedName
	return &d, held
}

// keptTags are the tags a new run does not replace: those of a source no
// step emits.
func keptTags(tags []storage.Tag) []storage.Tag {
	var out []storage.Tag
	for _, t := range tags {
		if !slices.Contains(stepTagSources, t.Source) {
			out = append(out, t)
		}
	}
	return out
}

// keptMentions are the stored mentions that were not extracted from the
// object's text: those whose provenance names anything but raw_content.
// A mention with no provenance node was set by a person or a client, or
// extracted before nodes were kept: it stays only when the stored text
// does not name it (one the text names is re-derived by the extractor).
func keptMentions(obj *storage.KnowledgeObject) []uri.URI {
	var out []uri.URI
	for _, m := range obj.Mentions {
		node := obj.Graph.MentionNode(m.String())
		switch {
		case node == nil:
			if !strings.Contains(obj.RawContent, mentionText(m)) {
				out = append(out, m)
			}
		case node.Metadata[storage.ProvenanceSourceField] != storage.MentionSourceRawContent:
			out = append(out, m)
		}
	}
	return out
}

// mentionText is the @namespace.slug form the text names a mention by.
func mentionText(m uri.URI) string {
	return "@" + strings.ReplaceAll(storage.MentionSlug(m), "/", ".")
}

// finishReanalysis applies what the steps may not decide to the derived
// draft: protected metadata, the tags and mentions the new run does not
// replace, and the content hash. A hash another object of the profile
// already holds is not taken: the draft takes no hash (the unique index
// skips an empty one) and records the other object, so both objects stay.
//
// stored is the object the steps ran on; replaced, when set, the stored
// object whose body stored replaces (ReanalyzeOptions.replaced): the
// content is judged changed against replaced's body, not stored's.
func (s *Service) finishReanalysis(ctx context.Context, stored, draft *storage.KnowledgeObject, recheck nearDuplicateCheck, replaced *storage.KnowledgeObject) error {
	before := stored
	if replaced != nil {
		before = replaced
	}
	// Detectors set type, subtype and content type from the content or the
	// source name; a person may have edited them. They change only with the
	// content.
	sameContent := pipeline.ContentBytes(draft) == before.RawContent
	if sameContent {
		draft.Type, draft.Subtype, draft.ContentType = before.Type, before.Subtype, before.ContentType
	}
	// The dedup step judged the content captured at ingest and is not run
	// again: once that content changed, its near-duplicate marker is
	// measured again against the object it names. A replaced body whose
	// marker cannot be measured loses it: it judged the old body.
	if !sameContent && draft.Metadata[metaDuplicateKind] == string(DuplicateSimilar) {
		if err := s.recheckNearDuplicate(ctx, draft, recheck, replaced != nil); err != nil {
			return fmt.Errorf("reanalyze: %w", err)
		}
	}
	// A step that stages items (dependency_enricher) leaves the work list
	// on the draft: ingest never stores it, so neither does a reanalysis.
	_, md, err := storageutil.TakeStagedItems(draft.Metadata)
	if err != nil {
		return fmt.Errorf("reanalyze: %w", err)
	}
	draft.Metadata = md
	draft.Metadata = storageutil.RestoreProtectedMetadata(draft.Metadata, stored.Metadata)
	storageutil.Submission{Hints: keptTags(stored.Tags), Mentions: keptMentions(stored)}.Apply(draft)

	return s.assignContentHash(ctx, draft, storageutil.DraftContentHash(pipeline.ContentBytes(draft), draft.Source, draft.Metadata))
}

// assignContentHash gives draft hash, unless another object of the profile
// already holds it: then draft takes no hash (the unique index skips an
// empty one) and records the other object, so both objects stay.
//
// The hash is read unscoped: the unique index sees every object, so a
// restricted writer must not take a hash a hidden object holds. The other
// object is recorded only when the viewer can see it.
func (s *Service) assignContentHash(ctx context.Context, draft *storage.KnowledgeObject, hash string) error {
	other, err := s.store.Objects().GetByContentHash(ctx, hash, draft.ProfileID)
	if err != nil {
		return fmt.Errorf("check content hash: %w", err)
	}
	if other != nil && other.ID != draft.ID {
		draft.ContentHash = ""
		vis, verr := s.Store(ctx).Objects().Get(ctx, other.ID)
		if errors.Is(verr, storage.ErrNotFound) {
			vis, verr = nil, nil
		}
		if verr != nil {
			return fmt.Errorf("check content hash: %w", verr)
		}
		if vis == nil {
			delete(draft.Metadata, metaDuplicateOf)
			delete(draft.Metadata, metaDuplicateKind)
			return nil
		}
		if draft.Metadata == nil {
			draft.Metadata = map[string]any{}
		}
		draft.Metadata[metaDuplicateOf] = other.ID
		draft.Metadata[metaDuplicateKind] = duplicateKindHash
		return nil
	}
	if draft.Metadata[metaDuplicateKind] == duplicateKindHash {
		delete(draft.Metadata, metaDuplicateOf)
		delete(draft.Metadata, metaDuplicateKind)
	}
	draft.ContentHash = hash
	return nil
}

// assignCaptureHash is assignContentHash for a new capture: hash first
// follows the held chain (heldHashChain), as the worker's reinforce does,
// so the capture takes the derived hash of content an object hidden from
// the caller holds, not no hash, and a repeat meeting the caller's own
// object on the chain records it (assignContentHash) exactly as a repeat
// of content no one else holds does. The hidden object is never named.
func (s *Service) assignCaptureHash(ctx context.Context, obj *storage.KnowledgeObject, hash string) error {
	hash, _, err := s.heldHashChain(ctx, hash, obj.ProfileID)
	if err != nil {
		return fmt.Errorf("check content hash: %w", err)
	}
	if hash == "" {
		obj.ContentHash = ""
		return nil
	}
	return s.assignContentHash(ctx, obj, hash)
}

// recheckNearDuplicate measures draft's near-duplicate marker again, by
// the measure and threshold of the dedup step (check). Still similar, the
// marker takes the new similarity; below the threshold, or with the object
// it names gone, it is dropped. With nothing to measure (no dedup step,
// similarity check off, no default model, no vector on either side) the
// marker stays as it was, unless dropUnmeasured: then it is dropped.
func (s *Service) recheckNearDuplicate(ctx context.Context, draft *storage.KnowledgeObject, check nearDuplicateCheck, dropUnmeasured bool) error {
	target, _ := draft.Metadata[metaDuplicateOf].(string)
	if target == "" {
		dropNearDuplicate(draft)
		return nil
	}
	other, err := s.Store(ctx).Objects().Get(ctx, target)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && other == nil) {
		dropNearDuplicate(draft)
		return nil
	}
	if err != nil {
		return fmt.Errorf("load near-duplicate %q: %w", target, err)
	}
	verdict, score := psteps.RecheckUnmeasured, 0.0
	if check != nil {
		if score, verdict, err = check.Recheck(ctx, draft, target); err != nil {
			return err
		}
	}
	switch verdict {
	case psteps.RecheckSimilar:
		draft.Metadata[metaDuplicateSimilarity] = score
	case psteps.RecheckBelow:
		dropNearDuplicate(draft)
	case psteps.RecheckUnmeasured:
		if dropUnmeasured {
			dropNearDuplicate(draft)
		}
	}
	return nil
}

// dropNearDuplicate removes draft's near-duplicate marker.
func dropNearDuplicate(draft *storage.KnowledgeObject) {
	delete(draft.Metadata, metaDuplicateOf)
	delete(draft.Metadata, metaDuplicateKind)
	delete(draft.Metadata, metaDuplicateSimilarity)
}

// persistReanalysis writes the re-derived object through the same path
// as UpdateObject, so object.updated is emitted, only over the row as it
// was loaded: one whose change_seq moved from changeSeq fails the write
// with storage.ErrObjectChanged, nothing written. Then, on a replaced body
// (opts.replaced), the object's vectors, all models, are deleted (they
// embed the old body), and the run's own are put (storeVectors).
// The row is the result: what follows (mention edges, fan-out) is logged
// when it fails and never undoes or hides the write.
func (s *Service) persistReanalysis(ctx context.Context, draft *storage.KnowledgeObject, changeSeq int64, opts ReanalyzeOptions) error {
	// The steps' tags enter storage here: a tag the rule refuses is
	// dropped and recorded, as on ingest.
	storage.DropInvalidTags(draft)
	row, err := s.storable(ctx, draft)
	if err != nil {
		return err
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.objects", draft.ID, events.ObjectUpdatedPayload{
		ObjectID: draft.ID,
		Type:     draft.Type,
	})
	// A replaced body's draft is built on the stored row (replaceBodyOnce
	// reads it through writeTarget), so it goes through the row's driver;
	// any other draft is the caller's own reanalysis, through its store.
	drv := s.Store(ctx)
	if opts.replaced != nil {
		drv = s.rowDriver(ctx)
	}
	orphans, err := blob.UpdateObjectUnchanged(uctx, drv, row, changeSeq)
	if err != nil {
		return err
	}
	logOrphans("reanalyze", draft.ID, orphans)
	// Vectors go with the row write, before the edges and the fan-out: a
	// write that did not land leaves the object its vectors, and the run's
	// own are in place before a later replacement can race them.
	s.storeVectors(ctx, draft, row, opts.replaced != nil)
	if err := s.dropStaleMentionEdges(ctx, draft); err != nil {
		slog.Warn("reanalyze: stale mention edges not dropped", "object", draft.ID, "err", err)
	}
	if err := s.writeUserMentionEdges(ctx, draft); err != nil {
		slog.Warn("reanalyze: mention edges not written", "object", draft.ID, "err", err)
	}
	// The fan-out runs under the system scope the worker marked ctx with
	// (fanOutContext), as the worker's own fan-out does: the entity pages
	// and reverse edges it maintains are derived for the store, not
	// written as the job's principal sees it. Under a restricted principal
	// it would rewrite a page it sees from the rendered sources only (a
	// whole-object write the scoped store refuses) and create a second
	// page beside one hidden from it.
	if s.Cfg.FanOut.Enabled && !opts.noFanOut {
		if _, err := s.FanOut(fanOutContext(ctx), draft.ID); err != nil {
			slog.Warn("reanalyze: fan-out failed", "object", draft.ID, "err", err)
		}
	}
	s.publish(ctx, ev)
	return nil
}

// dropStaleMentionEdges deletes, in both directions, the mention edges of
// obj that name an entity obj no longer mentions, whatever their source.
func (s *Service) dropStaleMentionEdges(ctx context.Context, obj *storage.KnowledgeObject) error {
	kept := make([]string, 0, len(obj.Mentions))
	for _, m := range obj.Mentions {
		kept = append(kept, storage.MentionTarget(m))
	}
	edges, err := s.Store(ctx).Edges().ListFrom(ctx, storage.EdgeEndpointObject, obj.ID)
	if err != nil {
		return fmt.Errorf("list mention edges: %w", err)
	}
	var drop []storage.EdgeMatch
	for _, e := range edges {
		if e.EdgeType != storage.EdgeTypeMentions || e.ToType != storage.EdgeEndpointEntity || slices.Contains(kept, e.ToID) {
			continue
		}
		drop = append(drop, storage.EdgeMatch{
			FromType: storage.EdgeEndpointObject, FromID: obj.ID,
			ToType: storage.EdgeEndpointEntity, ToID: e.ToID,
			EdgeTypes: []string{storage.EdgeTypeMentions},
		}, storage.EdgeMatch{
			FromType: storage.EdgeEndpointEntity, FromID: e.ToID,
			ToType: storage.EdgeEndpointObject, ToID: obj.ID,
			EdgeTypes: []string{storage.EdgeTypeMentionedIn},
		})
	}
	if len(drop) == 0 {
		return nil
	}
	if _, err := s.Store(ctx).Edges().DeleteMatching(ctx, drop); err != nil {
		return fmt.Errorf("delete stale mention edges: %w", err)
	}
	return nil
}

// storeVectors is the vector step of a re-derive write that landed as
// row: on a replaced body it deletes the object's vectors under every
// model first (they embed the old body), then replaces the vectors of
// each model the run produced; other models' rows stay. Vectors are
// additive: a failure is logged, never fails the write.
//
// A body written since (a raw replacement, which deletes vectors and
// writes none) is not given this run's vectors: when the stored body is
// not row's after the put, they embed a body the object no longer holds
// and are deleted again.
func (s *Service) storeVectors(ctx context.Context, draft, row *storage.KnowledgeObject, replaced bool) {
	if replaced {
		s.dropStaleVectors(ctx, draft.ID)
	}
	emb := s.Store(ctx).Embeddings()
	if emb == nil {
		return
	}
	var stored error
	if len(draft.Vectors) > 0 {
		if err := emb.Put(ctx, draft.ID, draft.Vectors); err != nil {
			slog.Warn("reanalyze: embeddings not stored", "object", draft.ID, "err", err)
			stored = err
		}
	}
	migrate.QueueRepair(ctx, s.store.Jobs(), draft.ID, draft, stored)
	if len(draft.Vectors) == 0 || stored != nil {
		return
	}
	// The stored row, not the caller's view of it: a restricted viewer's
	// copy is rendered and never equals the row.
	now, err := s.rowDriver(ctx).Objects().Get(ctx, draft.ID)
	if err != nil || now == nil || now.RawContent == row.RawContent {
		return
	}
	if err := emb.DeleteObject(ctx, draft.ID); err != nil {
		slog.Warn("reanalyze: vectors of a replaced body not deleted", "object", draft.ID, "err", err)
	}
}
