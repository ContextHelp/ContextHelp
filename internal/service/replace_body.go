package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// replaceBodyAttempts bounds how often ReplaceBody loads the object again
// after a write landed on it between its load and its own write.
const replaceBodyAttempts = 3

// ReplaceBody applies a re-submission that carries a body to the stored
// object id, which its source key names, and reports what it did
// (storageutil.ReplaceOutcome):
//
//   - NotABody, nothing written: the pipeline (r.Pipeline, else the
//     stored one) fetches its content, stages a container's items or
//     reads the source file. The submitted content is a locator or a
//     container export, not the object's body: the caller runs the
//     pipeline as before.
//   - BodyKept: the content is the stored body, binary content under
//     r.Raw (never a replacement), or the stored object is encrypted. An encrypted body is never replaced. A body that decrypts
//     and differs is refused (below); one that cannot be decrypted cannot
//     be told apart and is kept. The submission (note, data, hints,
//     mentions, expiry) is applied and the object reinforced here, on the
//     row as just loaded and only while it is unchanged, so a write that
//     landed since is never undone by a stale snapshot of the caller's.
//   - BodyReplaced: the object keeps its ID and the new content replaces
//     its body (raw_content and text_content). Everything derived from
//     the old body is cleared first, whatever pipeline derived it:
//     summaries, sections, decisions, tasks, the tags and mentions steps
//     produced, the graph nodes and edges steps produced, every metadata
//     key but the caller's data and the ambient envelope, the content
//     hash, and the object's vectors (all models). The submission is
//     applied. Then r.Raw: stored as a raw capture of the new body
//     (status raw when active or raw, else kept; no pipeline); otherwise re-derived from the new body
//     through the reanalysis flow (reanalyzeLoaded) with the steps the
//     registry can run, in one write (a raw object becomes active).
//     That run is in no upgrade run and charges no budget: its cost is
//     not returned, and a model call no price covers is logged, as in an
//     unbudgeted re-derive.
//
// The write lands only on the object as loaded: when another write
// landed in between, the object is loaded again and the submission
// applied to it, up to replaceBodyAttempts times, then
// storage.ErrObjectChanged.
//
// Refused with upgrade.ErrCannotReanalyze, nothing written: an encrypted
// object whose body decrypts to other content, a per-capture encryption
// request, an object that keeps a captured binary original, and
// (pipeline) every refusal of a reanalysis; with storage.ErrObjectHeld: a
// held object; with ErrOwnerOnlyField: a stance a restricted principal
// sends (owner-private). A restricted principal's note is left out: the
// stored note stays the owner's (ownerNote).
func (s *Service) ReplaceBody(ctx context.Context, id string, r storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error) {
	if err := refuseRestrictedStance(ctx, r.Submission.Stance != nil); err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w", err)
	}
	r.Submission = ownerNote(ctx, r.Submission)
	for attempt := 1; ; attempt++ {
		out, err := s.replaceBodyOnce(ctx, id, r)
		if errors.Is(err, storage.ErrObjectChanged) && attempt < replaceBodyAttempts {
			continue
		}
		if err == nil && out != storageutil.NotABody {
			err = s.applyReplacedStance(ctx, id, r.Submission)
		}
		return out, err
	}
}

// applyReplacedStance sets the submission's stance on the object a body
// replacement settled on (kept or replaced), keeping history. A
// restricted submitter's stance never reaches here: ReplaceBody refuses
// it with ErrOwnerOnlyField before anything is written.
func (s *Service) applyReplacedStance(ctx context.Context, id string, sub storageutil.Submission) error {
	if err := sub.ApplyStance(ctx, s.Store(ctx).Objects(), id, time.Now().UTC().Truncate(time.Second)); err != nil {
		return fmt.Errorf("replace body: %w", err)
	}
	return nil
}

// replaceBodyOnce is one attempt of ReplaceBody, on the object as loaded
// now.
func (s *Service) replaceBodyOnce(ctx context.Context, id string, r storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error) {
	seen, err := s.loadForReanalysis(ctx, id)
	if err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w", err)
	}
	// A restricted caller's copy is rendered: the body is judged, the
	// submission applied and the object written on the stored row.
	stored, _, err := s.writeTarget(ctx, seen)
	if err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w", err)
	}
	if !r.Raw {
		name := r.Pipeline
		if name == "" {
			name = stored.Pipeline
		}
		if !s.derivesBody(name) {
			return storageutil.NotABody, nil
		}
	}
	// Binary content is never a body replacement (the worker's rule for a
	// pipeline submission too): the stored body stays and the submission
	// is applied.
	if r.Raw && blobref.NeedsBlob(r.Content) {
		return s.keepBody(ctx, stored, r)
	}
	cur := *stored
	if err := s.resolveContent(ctx, &cur); err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w", err)
	}
	if cur.Encrypted {
		if s.encryptedBodyDiffers(ctx, &cur, r.Content) {
			return storageutil.BodyKept, fmt.Errorf("replace body: %w: object %q is encrypted and its body is never replaced", upgrade.ErrCannotReanalyze, id)
		}
		return s.keepBody(ctx, stored, r)
	}
	if cur.RawContent == r.Content {
		return s.keepBody(ctx, stored, r)
	}
	if r.Encrypt {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w: object %q: per-capture encryption is not applied to a replaced body", upgrade.ErrCannotReanalyze, id)
	}
	if err := s.refuseReplaceBody(ctx, &cur); err != nil {
		return storageutil.BodyKept, err
	}

	next := replacedBodyDraft(&cur, r)
	if r.Raw {
		if err := s.replaceRawBody(ctx, &cur, next, r.Submission); err != nil {
			return storageutil.BodyKept, err
		}
		// Nothing derived the raw body: no signature to be current with.
		s.stampDerivation(ctx, id, "")
		return storageutil.BodyReplaced, nil
	}
	r.Submission.Apply(next)
	if r.Pipeline != "" {
		next.Pipeline = r.Pipeline
	}
	// A fresh analysis of the body stores an active object.
	if next.Status == "raw" {
		next.Status = storage.ObjectStatusActive
	}
	var ran reanalysisRan
	versioned, _, err := s.reanalyzeLoaded(ctx, next, ReanalyzeOptions{replaced: &cur, noFanOut: r.NoFanOut, ran: &ran})
	if err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w", err)
	}
	// The object carries the signature of what just derived it: the
	// current pipeline's, so the re-derive job does not run it again, less
	// the steps that could not run (no LLM, say), so it runs those once
	// they can.
	// When no signature can be told, "" is stamped: the old body's must
	// not stay on the new one, and the re-derive job takes it up.
	sig, _ := s.derivedSignature(ctx, versioned, ran)
	s.stampDerivation(ctx, id, sig)
	return storageutil.BodyReplaced, nil
}

// keepBody applies r's submission to stored, the stored row as just
// loaded (writeTarget) whose body is kept (the note sealed on an
// encrypted object), reinforces it, and writes it only while its row is
// unchanged
// (storage.ErrObjectChanged otherwise: ReplaceBody loads again).
func (s *Service) keepBody(ctx context.Context, stored *storage.KnowledgeObject, r storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error) {
	fields, err := r.Submission.ApplySealed(ctx, stored, s.noteKeys())
	if err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: %w", err)
	}
	if r.ExpiresAt != nil {
		stored.ExpiresAt = utcTimePtr(r.ExpiresAt)
		stored.ExpiryScope = strings.TrimSpace(r.ExpiryScope)
		fields = append(fields, "expires_at")
	}
	now := time.Now().UTC()
	stored.ReinforcementCount++
	stored.LastReinforcedAt = &now
	stored.UpdatedAt = now
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.analyze", stored.ID, events.ObjectUpdatedPayload{
		ObjectID: stored.ID,
		Type:     stored.Type,
		Fields:   fields,
	})
	if err := s.rowDriver(uctx).Objects().UpdateUnchanged(uctx, stored, stored.ChangeSeq); err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: update by source key: %w", err)
	}
	if err := s.writeUserMentionEdges(ctx, stored); err != nil {
		return storageutil.BodyKept, fmt.Errorf("replace body: user mentions: %w", err)
	}
	s.publish(ctx, ev)
	return storageutil.BodyKept, nil
}

// derivedSignature is the derivation signature of an object the pipeline
// versioned just derived (ran says how). It is the pipeline's current
// signature when every step ran. When a generative step could not (left
// out for a missing LLM or vision provider, or on a stub or unusable
// one), it is the signature of the entries that did run, recorded so the
// re-derive job reads the steps that did not as added and runs them once
// the provider is there. ok is false when the pipeline has no signature.
func (s *Service) derivedSignature(ctx context.Context, versioned string, ran reanalysisRan) (string, bool) {
	rec, ok := pipeline.CurrentRecord(s.Pipes, versioned)
	if !ok {
		return "", false
	}
	if len(ran.gaps) == 0 || len(rec.Entries) == 0 {
		return rec.Sig, true
	}
	var entries []string
	for _, e := range rec.Entries {
		if !ran.gapEntry(e) {
			entries = append(entries, e)
		}
	}
	if len(entries) == len(rec.Entries) {
		return rec.Sig, true
	}
	sig := pipeline.SignatureOfEntries(rec.Pipeline, entries)
	rs, ok := s.store.Objects().(storage.RederiveStore)
	if !ok {
		return "", false
	}
	if err := rs.UpsertDerivationSignature(context.WithoutCancel(ctx), sig, rec.Pipeline, entries); err != nil {
		slog.Warn("replace body: partial derivation signature not recorded", "pipeline", versioned, "err", err)
		return "", false
	}
	return sig, true
}

// stampDerivation sets object id's derivation signature to sig, alone, as
// the re-derive job stamps it (the change_seq triggers skip such a
// write). The body is already written: a failure is logged, and at worst
// the re-derive job derives the object once more.
func (s *Service) stampDerivation(ctx context.Context, id, sig string) {
	ds, ok := s.store.Objects().(storage.DerivationStore)
	if !ok {
		return
	}
	if err := ds.StampDerivation(context.WithoutCancel(ctx), id, sig); err != nil {
		slog.Warn("replace body: derivation signature not stamped", "object", id, "err", err)
	}
}

// derivesBody reports whether the pipeline named name derives an object
// from the content it is given: none of its steps fetches the content
// from the network, stages a container's items, or reads the source
// file. A name the registry does not know (nor its family, for a
// versioned name) does not: the job's pipeline
// run reports it as before. An empty name does (the reanalysis refuses
// an object no pipeline derived).
func (s *Service) derivesBody(name string) bool {
	if name == "" {
		return true
	}
	if s.Pipes == nil {
		return false
	}
	pipe, err := s.Pipes.Get(name)
	if err != nil {
		// A stored versioned name ("family@vN") the registry no longer
		// holds: its family's current pipeline, as the reanalysis resolves
		// it.
		family, _, ok := pipeline.ParseVersionedName(name)
		if !ok || family == "" || family == name {
			return false
		}
		if pipe, err = s.Pipes.Get(family); err != nil {
			return false
		}
	}
	for _, st := range pipe.Steps {
		n := st.Name()
		if networkSteps[n] || containerSteps[n] || sourceReadingSteps[n] {
			return false
		}
	}
	return true
}

// encryptedBodyDiffers reports whether obj, encrypted, provably holds a
// body other than content: it decrypts, and to other content. Without a
// key, or when it does not decrypt, it cannot be told and reports false.
func (s *Service) encryptedBodyDiffers(ctx context.Context, obj *storage.KnowledgeObject, content string) bool {
	if s.keyProvider == nil {
		return false
	}
	plain := *obj
	plain.Summaries = append([]string(nil), obj.Summaries...)
	if err := s.DecryptObject(ctx, &plain); err != nil {
		return false
	}
	return plain.RawContent != content
}

// replacedBodyDraft is cur with r's body and nothing derived from cur's:
// what an ingest of the new body starts from, on cur's row. It keeps what
// no step derives: the identity, source, profile, status, note, classes,
// reminders, expiry (r's when set), the tags and mentions no step
// produced, the graph nodes and edges no step produced, and the metadata
// keys a step may not set (the caller's data, the ambient envelope), with
// r's ambient context landed. A near-duplicate marker of the dedup step
// stays for the reanalysis to measure again; one a content hash made is
// decided again by the write.
func replacedBodyDraft(cur *storage.KnowledgeObject, r storageutil.BodyReplacement) *storage.KnowledgeObject {
	next := *cur
	next.Metadata = storageutil.RestoreProtectedMetadata(nil, cur.Metadata)
	if cur.Metadata[metaDuplicateKind] == string(DuplicateSimilar) {
		if next.Metadata == nil {
			next.Metadata = map[string]any{}
		}
		for _, k := range []string{metaDuplicateOf, metaDuplicateKind, metaDuplicateSimilarity} {
			if v, ok := cur.Metadata[k]; ok {
				next.Metadata[k] = v
			}
		}
	}
	next.RawContent = r.Content
	next.TextContent = ""
	next.ContentHash = ""
	next.ContentType = ""
	next.Summaries, next.Sections, next.Decisions, next.Tasks = nil, nil, nil, nil
	next.Tags = keptTags(cur.Tags)
	next.Mentions = keptMentions(cur)
	next.Graph = bodyIndependentGraph(cur.Graph)
	next.Vectors = nil
	next.BlobContent = nil
	next.DerivationSig = ""
	if r.ExpiresAt != nil {
		next.ExpiresAt = utcTimePtr(r.ExpiresAt)
		next.ExpiryScope = strings.TrimSpace(r.ExpiryScope)
	}
	storageutil.ApplyAmbient(&next, r.Ambient)
	now := time.Now().UTC()
	next.ReinforcementCount++
	next.LastReinforcedAt = &now
	next.UpdatedAt = now
	return &next
}

// bodyIndependentGraph is g without what a step produced from the body:
// on a stamped graph, every node and edge stamped with a step, and the
// edges that touch such a node; on a legacy graph (no stamps), every
// node but the entity_mention nodes of mentions not extracted from the
// raw content, and their edges. nil when nothing is left.
func bodyIndependentGraph(g *storage.ObjectGraph) *storage.ObjectGraph {
	if g == nil {
		return nil
	}
	out := &storage.ObjectGraph{Stamped: g.Stamped}
	kept := map[string]bool{}
	for _, n := range g.Nodes {
		var keep bool
		if g.Stamped {
			keep = n.ProducedBy() == ""
		} else {
			keep = n.NodeType == storage.NodeTypeEntityMention &&
				n.Metadata[storage.ProvenanceSourceField] != storage.MentionSourceRawContent
		}
		if !keep {
			continue
		}
		n.Metadata = storageutil.CloneMetadata(n.Metadata)
		out.Nodes = append(out.Nodes, n)
		kept[n.ID] = true
	}
	for _, e := range g.Edges {
		if (g.Stamped && e.ProducedBy() != "") || !kept[e.FromID] || !kept[e.ToID] {
			continue
		}
		e.Metadata = storageutil.CloneMetadata(e.Metadata)
		out.Edges = append(out.Edges, e)
	}
	if len(out.Nodes) == 0 && len(out.Edges) == 0 {
		return nil
	}
	return out
}

// refuseReplaceBody reports why obj's body must not be replaced, or nil:
// it is held, or keeps a captured binary original a text body cannot
// stand in for. (An encrypted body is never replaced: ReplaceBody keeps
// it before this.)
func (s *Service) refuseReplaceBody(ctx context.Context, obj *storage.KnowledgeObject) error {
	// Unscoped, as refuseReanalyze reads it: a restricted writer must not
	// get past a hold it cannot read.
	if holds := s.store.Holds(); holds != nil {
		held, err := holds.IsHeld(ctx, obj.ID)
		if err != nil {
			return fmt.Errorf("replace body: check hold of %q: %w", obj.ID, err)
		}
		if held {
			return fmt.Errorf("replace body: object %q: %w", obj.ID, storage.ErrObjectHeld)
		}
	}
	if _, ok := blob.OriginalOf(obj); ok {
		return fmt.Errorf("replace body: %w: object %q keeps a captured binary original", upgrade.ErrCannotReanalyze, obj.ID)
	}
	return nil
}

// replaceRawBody writes next (replacedBodyDraft of cur) as a raw capture
// of its body, as a fresh raw capture stores it: status raw (kept when
// archived, discarded or inbox), no pipeline,
// no near-duplicate marker (no dedup judged the body), the submission
// applied, the content hash recomputed (a hash another object holds is
// recorded, not taken), and the object's vectors deleted after the write: a raw capture
// has none until they are computed (`ctxt embeddings migrate`, a manual run). The write lands
// only on cur's row as loaded (storage.ErrObjectChanged otherwise).
func (s *Service) replaceRawBody(ctx context.Context, cur, next *storage.KnowledgeObject, sub storageutil.Submission) error {
	next.Pipeline = ""
	// Only an active object becomes raw; archived, discarded and inbox
	// objects keep their status, as under a derived replacement.
	if next.Status == storage.ObjectStatusActive || next.Status == "" {
		next.Status = "raw"
	}
	dropNearDuplicate(next)
	if len(next.Metadata) == 0 {
		next.Metadata = nil
	}
	fields := sub.Apply(next)
	next.TextContent = projection.BodyText(next)
	if err := s.assignContentHash(ctx, next, storageutil.ContentHash(next.RawContent, next.Source)); err != nil {
		return fmt.Errorf("replace body: %w", err)
	}
	row, err := s.storable(ctx, next)
	if err != nil {
		return fmt.Errorf("replace body: %w", err)
	}
	uctx, ev := s.announce(ctx, events.TopicObjectUpdated, "service.analyze", next.ID, events.ObjectUpdatedPayload{
		ObjectID: next.ID,
		Type:     next.Type,
		Fields:   rawReplacedFields(cur, next, fields),
	})
	orphans, err := blob.UpdateObjectUnchanged(uctx, s.rowDriver(ctx), row, cur.ChangeSeq)
	if err != nil {
		return fmt.Errorf("replace body: %w", err)
	}
	logOrphans("replace body", next.ID, orphans)
	// After the write, never before: a write that did not land (the row
	// changed, a hold) must leave the object its vectors.
	s.dropStaleVectors(ctx, next.ID)
	if err := s.dropStaleMentionEdges(ctx, next); err != nil {
		return fmt.Errorf("replace body: %w", err)
	}
	if err := s.writeUserMentionEdges(ctx, next); err != nil {
		return fmt.Errorf("replace body: user mentions: %w", err)
	}
	s.publish(ctx, ev)
	return nil
}

// rawReplacedFields names the fields a raw body replacement changed on
// cur: the body and what was derived from it, plus the submission's own
// (sub, as Submission.Apply reported them).
func rawReplacedFields(cur, next *storage.KnowledgeObject, sub []string) []string {
	out := []string{"raw_content", "text_content", "content_hash"}
	add := func(changed bool, f string) {
		if changed && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	add(len(cur.Summaries) > 0, "summaries")
	add(len(cur.Sections) > 0, "sections")
	add(len(cur.Decisions) > 0, "decisions")
	add(len(cur.Tasks) > 0, "tasks")
	add(len(cur.Tags) != len(next.Tags), "tags")
	add(len(cur.Mentions) != len(next.Mentions), "mentions")
	add(cur.Graph != nil, "graph")
	add(!reflect.DeepEqual(cur.Metadata, next.Metadata), "metadata")
	add(cur.Pipeline != "", "pipeline")
	add(cur.Status != next.Status, "status")
	for _, f := range sub {
		add(true, f)
	}
	return out
}

// dropStaleVectors deletes object id's vectors under every model: they
// embed a body the object no longer holds. It runs after the body's write
// landed, so a failure is logged: the write is the result and a retry
// finds the body kept.
func (s *Service) dropStaleVectors(ctx context.Context, id string) {
	emb := s.Store(ctx).Embeddings()
	if emb == nil {
		return
	}
	if err := emb.DeleteObject(ctx, id); err != nil {
		slog.Warn("replace body: vectors of the old body not deleted", "object", id, "err", err)
	}
}

// ReplaceBodyHook is ReplaceBody for the worker (jobs.WorkerPool.
// SetReplaceBody): a refusal is a pipeline.PermanentError, so the job
// fails at once with its reason instead of retrying. It runs under the
// viewer the worker bound ctx to (the job's, JobScope); scope gives a
// context that carries none its viewer, and is the scope the fan-out
// after the replacement runs under (withFanOutScope).
func (s *Service) ReplaceBodyHook(scope func(context.Context) context.Context) func(context.Context, string, storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error) {
	return func(ctx context.Context, id string, r storageutil.BodyReplacement) (storageutil.ReplaceOutcome, error) {
		if _, ok := sharing.FromContext(ctx); !ok && scope != nil {
			ctx = scope(ctx)
		}
		ctx = withFanOutScope(ctx, scope)
		out, err := s.ReplaceBody(ctx, id, r)
		if errors.Is(err, upgrade.ErrCannotReanalyze) || errors.Is(err, storage.ErrObjectHeld) {
			return out, &pipeline.PermanentError{Err: err}
		}
		return out, err
	}
}

type fanOutScopeCtx struct{}

// withFanOutScope marks ctx with scope, the system scope the caller (the
// worker) runs housekeeping under: the fan-out after a reanalysis runs
// under it (fanOutContext), as the worker's own fan-out does, whatever
// viewer the job bound ctx to. A nil scope marks nothing.
func withFanOutScope(ctx context.Context, scope func(context.Context) context.Context) context.Context {
	if scope == nil {
		return ctx
	}
	return context.WithValue(ctx, fanOutScopeCtx{}, scope)
}

// fanOutContext is ctx under the scope withFanOutScope marked it with, or
// ctx itself when none was.
func fanOutContext(ctx context.Context) context.Context {
	if scope, ok := ctx.Value(fanOutScopeCtx{}).(func(context.Context) context.Context); ok {
		return scope(ctx)
	}
	return ctx
}
