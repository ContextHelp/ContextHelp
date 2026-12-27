// ReanalyzeObject re-runs the active pipeline against an
// existing object's RawContent and atomically replaces its projection.
// Used by the reingest_selective worker (ADR-070 §1) to upgrade
// objects whose stored projection was produced by an older pipeline version.
//
// Re-analysis is in-process and synchronous: unlike Analyze (which enqueues
// a worker job), ReanalyzeObject runs the pipeline steps inline so the
// caller can drive a deterministic for-loop over a selector's matching set
// without coordinating with the queue. The object's ID is preserved.

package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// ReanalyzeObject re-runs the registry's currently-installed pipeline for
// the object's family against the stored RawContent, then atomically
// replaces the object's derived projection (Summaries, Sections, auto Tags and Mentions,
// Decisions, Tasks, Graph, step metadata) and bumps the `Pipeline` stamp to the
// new versioned name.
//
// Returns:
//   - newPipelineVersion: the versioned name that was stamped, e.g.
//     "text.short@v1". Always returned with a "@vN" suffix per ADR-070 §2.
//   - costUSD: the cost in USD of the model calls this re-analysis made
//     (llm, vision, summarization, embedding), at catalog prices, returned
//     whether or not it then failed: the calls were made. A local model is
//     free; a call no price is known for (no catalog price, an operator's
//     own server off this network, a hosted reply without usage) counts
//     nothing and is logged, and in a budgeted upgrade run fails the
//     reanalysis (upgrade.ErrUnpricedModel), nothing written.
//   - err: any pipeline / storage failure.
//
// Errors:
//   - the object does not exist or has empty RawContent (cannot re-run);
//   - the registry has no pipeline that resolves to the object's family;
//   - the pipeline run itself fails;
//   - the object is encrypted or held (upgrade.ErrCannotReanalyze): nothing is written;
//   - the object was written since it was loaded (storage.ErrObjectChanged,
//     retryable): nothing is written, the newer write stands.
func (s *Service) ReanalyzeObject(ctx context.Context, id string) (newPipelineVersion string, costUSD float64, err error) {
	return s.ReanalyzeObjectWith(ctx, id, ReanalyzeOptions{})
}

// ReanalyzeObjectWith is ReanalyzeObject with options. By default the
// steps that fetch from the network are not run: the object is re-derived
// from its stored content. A pipeline that cannot run without a fetch is
// refused with upgrade.ErrCannotReanalyze before anything is written.
func (s *Service) ReanalyzeObjectWith(ctx context.Context, id string, opts ReanalyzeOptions) (newPipelineVersion string, costUSD float64, err error) {
	obj, err := s.loadForReanalysis(ctx, id)
	if err != nil {
		return "", 0, err
	}
	return s.reanalyzeLoaded(ctx, obj, opts)
}

// reanalyzeLoaded is ReanalyzeObjectWith on obj, an object already loaded:
// the stored one, or the stored one with a replaced body (ReplaceBody). The
// steps run on obj's content and the result is written over obj's row.
// costUSD and the unpriced-call handling are ReanalyzeObject's.
func (s *Service) reanalyzeLoaded(ctx context.Context, obj *storage.KnowledgeObject, opts ReanalyzeOptions) (newPipelineVersion string, costUSD float64, err error) {
	id := obj.ID
	if err := s.refuseReanalyze(ctx, obj); err != nil {
		return "", 0, err
	}
	src, err := s.reanalyzeSource(ctx, id, obj)
	if err != nil {
		return "", 0, err
	}
	pipe, versionedName, recheck, err := s.reanalyzePipeline(id, obj, opts.AllowNetwork)
	if err != nil {
		return "", 0, err
	}
	if err := refuseSourceReading(pipe, obj); err != nil {
		return "", 0, err
	}
	if opts.replaced == nil {
		if err := refuseMissingGenerative(ctx, pipe, id); err != nil {
			return "", 0, err
		}
	} else if opts.ran != nil {
		*opts.ran = reanalysisRan{gaps: missingGenerative(ctx, pipe)}
	}

	// The draft is a full copy of the stored object; only the fields a
	// step of this pipeline produces are cleared.
	produced := producedFields(pipe)
	fetches := opts.AllowNetwork && slices.ContainsFunc(pipe.Steps, fetchesFromNetwork)
	draft, held := reanalyzeDraft(obj, versionedName, produced, stepNames(pipe), fetches)

	if opts.replaced == nil {
		if err := refuseDroppedOriginal(obj, draft, pipe); err != nil {
			return "", 0, err
		}
	}
	if err := keepOriginal(draft, pipe, src, id); err != nil {
		return "", 0, err
	}
	// Last before the steps, so everything that refuses an object on its own
	// terms comes first: a refused object is recorded as refused.
	if opts.Before != nil {
		if err := opts.Before(obj); err != nil {
			return "", 0, fmt.Errorf("reanalyze: %q: %w", id, err)
		}
	}
	var done reanalysisDone
	draft, done, err = runReanalysisSteps(ctx, id, pipe, draft)
	if err != nil {
		return "", done.costUSD, err
	}
	reattachHeldEdges(draft.Graph, held)
	if opts.Accept != nil {
		if err := opts.Accept(obj, draft); err != nil {
			return "", done.costUSD, fmt.Errorf("reanalyze: %q: %w: %w", id, upgrade.ErrRefreshRejected, err)
		}
	}
	if err := s.completeReanalysis(ctx, id, obj, draft, versionedName, recheck, opts, done); err != nil {
		return "", done.costUSD, err
	}
	return versionedName, done.costUSD, nil
}

// loadForReanalysis loads the object to reanalyse. One that does not exist
// is upgrade.ErrObjectGone: the lookup is the only place that says so.
func (s *Service) loadForReanalysis(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	obj, err := s.Store(ctx).Objects().Get(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, fmt.Errorf("reanalyze: load %q: %w: %w", id, upgrade.ErrObjectGone, err)
	}
	if err != nil {
		return nil, fmt.Errorf("reanalyze: load %q: %w", id, err)
	}
	if obj == nil {
		return nil, fmt.Errorf("reanalyze: object %q: %w: %w", id, upgrade.ErrObjectGone, storage.ErrNotFound)
	}
	return obj, nil
}

// completeReanalysis writes what the steps produced: the object, the
// vectors, and the callbacks that tell the caller what the run made.
func (s *Service) completeReanalysis(ctx context.Context, id string, obj, draft *storage.KnowledgeObject, versionedName string, recheck nearDuplicateCheck, opts ReanalyzeOptions, done reanalysisDone) error {
	if err := s.finishReanalysis(ctx, obj, draft, recheck, opts.replaced); err != nil {
		return fmt.Errorf("reanalyze: %q: %w", id, err)
	}
	draft.Pipeline = versionedName
	draft.UpdatedAt = time.Now().UTC()
	// The write lands only on the row as it was loaded (obj.ChangeSeq):
	// a write since (a replaced body, another run) is not undone.
	if err := s.persistReanalysis(ctx, draft, obj.ChangeSeq, opts); err != nil {
		return fmt.Errorf("reanalyze: persist %q: %w", id, err)
	}
	// The vectors were stored with the write (persistReanalysis).
	if opts.Calls != nil {
		opts.Calls(done.calls)
	}
	if opts.Fetched != nil {
		opts.Fetched(done.fetched)
	}
	return nil
}

// reanalyzeSource is what a re-analysis reads before it runs: the object's
// recorded original, and its bytes when they could be read.
type reanalyzeSource struct {
	orig         blob.Original
	hasOrig      bool
	content      string // the original's bytes, when haveOriginal
	haveOriginal bool
}

// reanalyzeSource resolves obj's content and finds its original.
func (s *Service) reanalyzeSource(ctx context.Context, id string, obj *storage.KnowledgeObject) (reanalyzeSource, error) {
	// A captured medium is re-analysed from the bytes that were
	// captured, not from the text an earlier run left in RawContent.
	// When RawContent is the original's own ref, resolving it below
	// reads those bytes once; otherwise the original is read here.
	orig, hasOrig := blob.OriginalOf(obj)
	ownRef := false
	if key, ok := obj.ContentRef(obj.RawContent); ok && hasOrig && key == orig.Key {
		ownRef = true
	}
	// The pipeline runs on the content, not on its blob:// ref.
	if err := s.resolveContent(ctx, obj); err != nil {
		if errors.Is(err, storage.ErrBlobNotFound) {
			return reanalyzeSource{}, fmt.Errorf("reanalyze: %w: %w", upgrade.ErrCannotReanalyze, err)
		}
		return reanalyzeSource{}, fmt.Errorf("reanalyze: %w", err)
	}
	originalContent, haveOriginal := "", false
	if hasOrig {
		if ownRef {
			originalContent, haveOriginal = obj.RawContent, true
		} else {
			content, err := blob.Content(ctx, s.Store(ctx).Blobs(), blobref.For(orig.Key))
			switch {
			case err == nil:
				originalContent, haveOriginal = content, true
			case errors.Is(err, storage.ErrBlobNotFound):
				// Keep going on the stored text, with the original's
				// recorded keys: one lost blob must not end an upgrade run.
				slog.Warn("reanalyze: original blob missing, using stored content",
					"object", id, "blob", orig.Key)
			default:
				return reanalyzeSource{}, fmt.Errorf("reanalyze: read original of %q: %w", id, err)
			}
		}
	}
	if obj.RawContent == "" && !haveOriginal {
		// Re-running the pipeline against an empty RawContent would
		// destroy the projection without rebuilding it. Refuse loudly so
		// the worker can mark this object as "skip, can't re-ingest" rather
		// than silently corrupt it.
		return reanalyzeSource{}, fmt.Errorf("reanalyze: %w: object %q has empty RawContent (cannot re-run pipeline)", upgrade.ErrCannotReanalyze, id)
	}
	return reanalyzeSource{orig: orig, hasOrig: hasOrig, content: originalContent, haveOriginal: haveOriginal}, nil
}

// reanalyzePipeline picks the registry's current pipeline for obj's family
// and the versioned name to stamp on the re-analysed object.
// The near-duplicate check is the registered pipeline's dedup step, which
// the run itself leaves out (nil when the pipeline has none).
func (s *Service) reanalyzePipeline(id string, obj *storage.KnowledgeObject, allowNetwork bool) (*pipeline.Pipeline, string, nearDuplicateCheck, error) {
	// Resolve the family from the stored stamp (never empty: refuseReanalyze).
	family := obj.Pipeline
	if parsed, _, ok := pipeline.ParseVersionedName(obj.Pipeline); ok && parsed != "" {
		family = parsed
	}
	subject := fmt.Sprintf("object %q", id)
	reg, versionedName, err := s.registeredPipeline(subject, family)
	if err != nil {
		return nil, "", nil, err
	}
	pipe, err := storedContentPipeline(reg, subject, allowNetwork)
	if err != nil {
		return nil, "", nil, err
	}
	return pipe, versionedName, nearDuplicateCheckOf(reg), nil
}

// runnablePipeline is the pipeline a reanalysis of family runs: the
// registry's current one, less the steps skipped on stored content (or
// none, with allowNetwork). The classification of a reanalysis uses it
// too, so the two cannot drift.
func (s *Service) runnablePipeline(subject, family string, allowNetwork bool) (*pipeline.Pipeline, string, error) {
	pipe, versionedName, err := s.registeredPipeline(subject, family)
	if err != nil {
		return nil, "", err
	}
	pipe, err = storedContentPipeline(pipe, subject, allowNetwork)
	if err != nil {
		return nil, "", err
	}
	return pipe, versionedName, nil
}

// registeredPipeline is the registry's current pipeline of family, with
// every step it was built with.
func (s *Service) registeredPipeline(subject, family string) (*pipeline.Pipeline, string, error) {
	// Pick the registry's currently-installed version for this family.
	// CurrentVersionForFamily returns the highest @vN registered. Fall
	// back to v0 when nothing matches (e.g. a custom pipeline with a bare
	// registration only) — pipeline.Registry.Get resolves that back to
	// the bare registration via the @v0 alias.
	curVer, known := CurrentVersionForFamily(s.Pipes, family)
	if !known {
		// CurrentVersionForFamily returned !known when no name in the
		// registry resolves to this family. Surface as a plain error
		// rather than re-detecting — the worker selector matched on
		// `pipeline=<family>@v0` so the caller is asserting this family
		// exists.
		return nil, "", fmt.Errorf("reanalyze: no pipeline registered for family %q (%s)", family, subject)
	}
	versionedName := pipeline.FormatVersionedName(family, curVer)

	pipe, err := s.Pipes.Get(versionedName)
	if err != nil {
		// Try bare; the registry resolves bare→@v0 via ParseVersionedName.
		pipe, err = s.Pipes.Get(family)
		if err != nil {
			return nil, "", fmt.Errorf("reanalyze: lookup pipeline %q: %w", versionedName, err)
		}
	}
	return pipe, versionedName, nil
}

// refuseDroppedOriginal refuses a pipeline that reads the media on an
// object whose original was deleted or left behind: only its artifact
// node is left, and its content is text.
func refuseDroppedOriginal(obj, draft *storage.KnowledgeObject, pipe *pipeline.Pipeline) error {
	if obj.Graph == nil || pipeline.HoldsBinary(draft) {
		return nil
	}
	n := obj.Graph.FindNode(obj.ID + "/" + storage.NodeTypeArtifact + "/0")
	if n == nil || n.Label != "original" || n.Metadata[storage.ArtifactMetaBlobKey] != nil {
		return nil
	}
	for _, step := range pipe.Steps {
		if pipeline.ReadsMediaBytes(step) {
			return fmt.Errorf("reanalyze: %w: object %q no longer has its original and step %s reads the media",
				upgrade.ErrCannotReanalyze, obj.ID, step.Name())
		}
	}
	return nil
}

// keepOriginal records the object's original on the draft, whether or not
// its bytes could be read: without it the update would free the blob. When
// the original is gone and the stored text stands in for it, a step that
// reads the media would run on text: the object is skipped instead.
func keepOriginal(draft *storage.KnowledgeObject, pipe *pipeline.Pipeline, src reanalyzeSource, id string) error {
	if !src.hasOrig {
		return nil
	}
	if src.haveOriginal {
		draft.RawContent = src.content
	}
	if err := blob.AttachOriginal(draft, src.orig, src.content); err != nil {
		return fmt.Errorf("reanalyze: %w", err)
	}
	if src.haveOriginal {
		return nil
	}
	for _, step := range pipe.Steps {
		if pipeline.ReadsMediaBytes(step) {
			return fmt.Errorf("reanalyze: %w: original of %q is lost and step %s reads the media",
				upgrade.ErrCannotReanalyze, id, step.Name())
		}
	}
	return nil
}

// runReanalysisSteps runs the steps over draft. Steps swallow a provider
// outage or an unusable reply and produce nothing; the call recorder tells
// that apart from content with nothing to enrich, and the run then fails
// before anything is written. The text then follows the final content.
func runReanalysisSteps(ctx context.Context, id string, pipe *pipeline.Pipeline, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, reanalysisDone, error) {
	runCtx, calls := providers.WithCallRecorder(ctx)
	preContent, preText := pipeline.ContentBytes(draft), draft.TextContent
	draft, err := pipeline.RunSteps(runCtx, pipe, draft)
	usd, unpricedErr := callsCost(ctx, id, calls)
	spent := reanalysisDone{costUSD: usd}
	if unpricedErr != nil {
		// A budgeted run cannot charge these calls: the run stops here.
		return nil, spent, fmt.Errorf("reanalyze: %q: %w, nothing written", id, unpricedErr)
	}
	if err != nil {
		return nil, spent, fmt.Errorf("reanalyze: %w", err)
	}
	if err := calls.Err(); err != nil {
		return nil, spent, fmt.Errorf("reanalyze: %q: %w, nothing written: %w", id, upgrade.ErrProviderFailed, err)
	}
	// Text derived before a step changed the content is not the new
	// content's. Then the text follows the final content as storage defaults
	// it at ingest (projection.BodyText): the step's text, else the content.
	if pipeline.ContentBytes(draft) != preContent && draft.TextContent == preText {
		draft.TextContent = ""
	}
	if !blobref.NeedsBlob(pipeline.ContentBytes(draft)) {
		draft.TextContent = projection.BodyText(draft)
	}
	return draft, reanalysisDone{calls: calls.Calls(), fetched: calls.Fetched(), costUSD: spent.costUSD}, nil
}

// callsCost is the cost of the model calls on calls (llm, vision,
// summarization, embedding), at catalog prices. A call no price covers (a
// hosted model the catalog does not price, a server of the operator's off
// this network, a hosted reply with no usage) counts nothing: in a
// budgeted upgrade run that is an error wrapping upgrade.ErrUnpricedModel,
// else each such model is logged, once per run (see upgrade.UnpricedCalls),
// so a budget that let it through is not silently wrong.
func callsCost(ctx context.Context, id string, calls *providers.CallRecorder) (float64, error) {
	usd, unpriced := calls.Cost(ctx)
	var models []string
	for _, u := range unpriced {
		if m := u.Name(); !slices.Contains(models, m) {
			models = append(models, m)
		}
	}
	warn, err := upgrade.UnpricedCalls(ctx, models)
	if err != nil {
		return usd, err
	}
	for _, m := range warn {
		slog.Warn("reanalyze: no price known for model calls, not counted against a budget",
			"object", id, "model", m)
	}
	return usd, nil
}

// reanalysisDone is what a run of the steps made: the provider calls it
// completed, by kind, the hosts it fetched from, and what its model calls
// (llm, vision, summarization, embedding) cost in USD (set even when the
// run failed).
type reanalysisDone struct {
	calls   map[string]int
	fetched []string
	costUSD float64
}
