package service

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	psteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// ReanalyzeOptions are the choices of one reanalysis. The zero value
// re-derives from the stored content only.
type ReanalyzeOptions struct {
	// AllowNetwork lets the steps that fetch from the network run, so a
	// reanalysis can refresh content from its source. Off by default: a
	// reanalysis must not replace a stored snapshot with whatever the
	// source serves now.
	AllowNetwork bool
	// Accept, when set, is called after the steps ran and before anything
	// is written, with the stored object and the candidate that would
	// replace it. An error keeps the stored object: nothing is written and
	// the reanalysis fails with upgrade.ErrRefreshRejected wrapping it. It
	// guards a refresh against a source that now serves something else.
	Accept func(before, after *storage.KnowledgeObject) error
	// Before, when set, is called with the stored object after it is loaded
	// and before any step runs, so before any request. An error ends the
	// reanalysis there, wrapped, and nothing is written.
	Before func(stored *storage.KnowledgeObject) error
	// Calls, when set, is called once after a reanalysis that succeeded,
	// with the number of provider calls of each kind (llm, vision,
	// embedding) it completed. A caller that must know a provider works
	// reads it there: only a call that was made proves anything.
	Calls func(completed map[string]int)
	// Fetched, when set, is called once after a reanalysis that succeeded,
	// with the hosts its fetches completed against (and the refresh guard
	// accepted): a source that answered. A caller that must tell a source
	// that is gone from a network that reaches nothing reads it there.
	Fetched func(hosts []string)
}

// networkSteps are the steps that fetch their content from outside the
// store. Everything that names a step by role lives in this file.
var networkSteps = map[string]bool{
	"url_fetcher":         true,
	"ibr_fetcher":         true,
	"feed_fetcher":        true,
	"enclosure_fetcher":   true,
	"youtube_captions":    true,
	"imap_fetcher":        true,
	"dropbox_fetcher":     true,
	"github_repo_fetcher": true,
}

// networkRequiredSteps fetch raw sidecar inputs (such as YouTube WebVTT files)
// that are not kept as stored originals yet, so stored-content reanalysis
// without AllowNetwork is refused instead of wiping timed sections.
var networkRequiredSteps = map[string]bool{
	"youtube_captions": true,
}

// IsNetworkStep reports whether the named step fetches its content from
// outside the store.
func IsNetworkStep(name string) bool { return networkSteps[name] }

// freshSourceSteps only make sense on content just acquired from its
// source (markup still to be cleaned, a response still to be routed by its
// type). They are skipped with the fetch they follow: run on the stored,
// already cleaned text they would strip or decode it a second time.
var freshSourceSteps = map[string]bool{
	"html_cleaner":        true,
	"content_type_router": true,
}

// containerSteps stage or enqueue the items of a container (a feed, a
// mailbox, an export, a folder). A pipeline holding one produces no
// content of its own: it cannot be re-derived from stored content, and
// running it again would enqueue the items again.
//
// dependency_enricher is not one: the object it runs on has content of its
// own (a repository, a page). It only records the dependencies it finds as
// artifact nodes and stages them under metadata items_to_enqueue. Nothing
// is enqueued, and the list is not stored: the ingest worker alone consumes
// it, from a fresh draft, and a reanalysis drops it as ingest does.
var containerSteps = map[string]bool{
	"item_enqueuer":     true,
	"batch_enqueuer":    true,
	"email_enqueuer":    true,
	"dropbox_enqueuer":  true,
	"item_deduplicator": true,
}

// sourceReadingSteps read the file at the object's source path (or the
// media there), not the stored bytes, so a reanalysis would read whatever
// is at the path now, or fail when it is gone, whether or not the object
// kept an original. A pipeline in which one would run is refused.
//
// subtitle_importer is listed for another reason: it parses the file's own
// text, which ingest replaces with the cue text, and the file is not kept as
// an original yet, so there is nothing to re-read. Once a step can reach the
// blob store and the original is kept, it leaves this list.
var sourceReadingSteps = map[string]bool{
	"pdf_extractor":     true,
	"office_extractor":  true,
	"audio_extractor":   true,
	"audio_transcriber": true,
	"subtitle_importer": true,
	"frame_sampler":     true,
	"speaker_diarizer":  true,
}

// ingestDecisionSteps decide, once and from the state of the store at
// ingest, what to do with a new object (is it a near-duplicate, is it
// suppressed). They are never run in a reanalysis: dedup would mark the
// object a duplicate of another, and under the drop policy flag it
// suppressed, from a store that has moved on since ingest.
var ingestDecisionSteps = map[string]bool{
	"dedup": true,
}

// nearDuplicateCheck measures again a near-duplicate marker on a
// re-derived draft (steps.DedupStep.Recheck).
type nearDuplicateCheck interface {
	Recheck(ctx context.Context, draft *storage.KnowledgeObject, targetID string) (float64, psteps.RecheckVerdict, error)
}

// nearDuplicateCheckOf is pipe's dedup step, or nil when it has none.
func nearDuplicateCheckOf(pipe *pipeline.Pipeline) nearDuplicateCheck {
	for _, st := range pipe.Steps {
		if c, ok := st.(nearDuplicateCheck); ok && st.Name() == "dedup" {
			return c
		}
	}
	return nil
}

// refuseSourceReading refuses obj when a step of pipe that reads the
// source would run on it. The two document extractors act only on their
// own subtype, which a format detector in the pipeline sets again from the
// source's extension.
func refuseSourceReading(pipe *pipeline.Pipeline, obj *storage.KnowledgeObject) error {
	hasDetector := false
	for _, st := range pipe.Steps {
		hasDetector = hasDetector || st.Name() == "format_detector"
	}
	for _, st := range pipe.Steps {
		if !sourceReadingSteps[st.Name()] {
			continue
		}
		switch st.Name() {
		case "pdf_extractor":
			if obj.Subtype != "pdf" && !hasDetector {
				continue
			}
		case "office_extractor":
			if obj.Subtype != "office" && !hasDetector {
				continue
			}
		}
		return fmt.Errorf("reanalyze: %w: object %q: step %s reads the source file, not the stored content",
			upgrade.ErrCannotReanalyze, obj.ID, st.Name())
	}
	return nil
}

// fetchDependentSteps need what only a fetch step provides (not the
// stored text), so they cannot run when the fetch is skipped.
var fetchDependentSteps = map[string]bool{
	"github_repo_mapper": true,
}

// fetchesFromNetwork reports whether step reads from the network.
func fetchesFromNetwork(step pipeline.PipelineStep) bool { return networkSteps[step.Name()] }

// storedContentPipeline returns pipe without its network and fresh-source
// steps, or
// ErrCannotReanalyze when a step left in needs what a skipped fetch
// provides. With allow the pipeline is returned as it is.
func storedContentPipeline(pipe *pipeline.Pipeline, subject string, allow bool) (*pipeline.Pipeline, error) {
	names := make([]string, len(pipe.Steps))
	for i, st := range pipe.Steps {
		names[i] = st.Name()
	}
	keep, err := storedContentStepIndices(names, allow)
	if err != nil {
		return nil, fmt.Errorf("reanalyze: %w: %s: %w", upgrade.ErrCannotReanalyze, subject, err)
	}
	out := *pipe
	out.Steps = nil
	for _, i := range keep {
		out.Steps = append(out.Steps, pipe.Steps[i])
	}
	return &out, nil
}

// storedContentStepIndices is, of the steps named steps (in pipeline
// order), the indices of the ones a reanalysis on stored content runs:
// the ingest decisions are dropped, and without allow so are the fetches
// and the fresh-source steps. The error says why the pipeline is not run
// on stored content at all: a step stages a container's items, or needs
// what a skipped fetch provides. The rules read step names alone, so the
// reanalysis and the pre-run budget check (StoredContentSteps) share them.
func storedContentStepIndices(steps []string, allow bool) ([]int, error) {
	for _, name := range steps {
		if containerSteps[name] {
			return nil, fmt.Errorf("step %s stages items, not content", name)
		}
	}
	var keep []int
	skipped := ""
	for i, name := range steps {
		if ingestDecisionSteps[name] {
			continue
		}
		if allow {
			keep = append(keep, i)
			continue
		}
		if networkRequiredSteps[name] {
			return nil, fmt.Errorf("step %s fetches sidecar captions from the network and cannot re-parse cues on stored content", name)
		}
		if networkSteps[name] {
			skipped = name
			continue
		}
		if freshSourceSteps[name] {
			continue
		}
		if skipped != "" && fetchDependentSteps[name] {
			return nil, fmt.Errorf("step %s needs the output of %s, which is not run on stored content", name, skipped)
		}
		keep = append(keep, i)
	}
	return keep, nil
}

// producedFields is the set of object fields the steps of pipe declare
// they write: a stored field outside it is left as stored.
func producedFields(pipe *pipeline.Pipeline) map[string]bool {
	out := map[string]bool{}
	for _, st := range pipe.Steps {
		for _, f := range st.Contract().Produces {
			out[f] = true
		}
	}
	return out
}

// refuseMissingGenerative refuses obj when a step of pipe needs an LLM or
// vision provider this build does not have: it was pruned for the missing
// capability, or it holds no usable provider, or only the stub. Run
// anyway, such a step produces heuristics or nothing, and the object
// would lose the LLM-made summaries, tags and mentions it has. A pipeline
// without a generative step is unaffected, and so is one whose user
// skip_steps removed the step. The embedding step is not judged here.
func refuseMissingGenerative(ctx context.Context, pipe *pipeline.Pipeline, id string) error {
	refuse := func(resource, step, why string) error {
		return fmt.Errorf("reanalyze: %w: object %q: %s provider %s for step %s",
			upgrade.ErrCannotReanalyze, id, resource, why, step)
	}
	for _, p := range pipe.Pruned {
		if res := p.Generative(); res != "" {
			return refuse(res, p.Name, "not available")
		}
	}
	for _, st := range pipe.Steps {
		ps, ok := pipeline.AsProviderStep(st)
		if !ok {
			if res := pipeline.GenerativeResourceOf(st.Contract()); res != "" {
				return refuse(res, st.Name(), "not available")
			}
			continue
		}
		for _, u := range ps.ProviderUses(ctx) {
			if u.Resource == pipeline.ResourceEmbedding {
				continue
			}
			switch {
			case u.Stub:
				return refuse(u.Resource, st.Name(), "is the stub backend")
			case !u.Usable:
				return refuse(u.Resource, st.Name(), "not available")
			}
		}
	}
	return nil
}
