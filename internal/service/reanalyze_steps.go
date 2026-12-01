package service

import (
	"context"
	"fmt"
	"strings"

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
	// replaced, when set, marks a run on a replaced body (ReplaceBody):
	// it is the stored object as loaded, with the body being replaced,
	// and the object run on is a copy holding the new body with every
	// derived field already cleared (replacedBodyDraft). The old derived
	// output describes the old body, so there is nothing a missing
	// generative provider would destroy: the new body is derived as an
	// ingest of it would be, with the steps the registry can run, and
	// the object's vectors are deleted after the write.
	replaced *storage.KnowledgeObject
	// noFanOut skips the post-write fan-out (a --no-fanout submission).
	noFanOut bool
	// ran, when set with replaced, receives what the run could not do
	// (the generative steps it lacked a provider for).
	ran *reanalysisRan
}

// reanalysisRan says what a run on a replaced body could not run.
type reanalysisRan struct {
	gaps []generativeGap
}

// gapEntry reports whether signature entry e (a step "name@version" or a
// model "resource=backend/model") belongs to a step or resource a gap
// names.
func (r reanalysisRan) gapEntry(e string) bool {
	for _, g := range r.gaps {
		if res, _, ok := strings.Cut(e, "="); ok && !strings.Contains(res, "@") {
			if res == g.resource {
				return true
			}
			continue
		}
		name := e
		if i := strings.LastIndex(e, "@"); i >= 0 {
			name = e[:i]
		}
		if name == g.step {
			return true
		}
	}
	return false
}

// generativeGap is a step of a pipeline that needs a generative resource
// (llm, vision) the build cannot give it, and why.
type generativeGap struct {
	resource, step, why string
}

// networkSteps are the steps that fetch their content from outside the
// store. Everything that names a step by role lives in this file.
var networkSteps = map[string]bool{
	"url_fetcher":         true,
	"ibr_fetcher":         true,
	"feed_fetcher":        true,
	"imap_fetcher":        true,
	"dropbox_fetcher":     true,
	"github_repo_fetcher": true,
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
var sourceReadingSteps = map[string]bool{
	"pdf_extractor":     true,
	"office_extractor":  true,
	"audio_extractor":   true,
	"audio_transcriber": true,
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
	gaps := missingGenerative(ctx, pipe)
	if len(gaps) == 0 {
		return nil
	}
	g := gaps[0]
	return fmt.Errorf("reanalyze: %w: object %q: %s provider %s for step %s",
		upgrade.ErrCannotReanalyze, id, g.resource, g.why, g.step)
}

// missingGenerative lists the steps of pipe that lack the generative
// resource they need, in the order refuseMissingGenerative judges them.
func missingGenerative(ctx context.Context, pipe *pipeline.Pipeline) []generativeGap {
	var gaps []generativeGap
	for _, p := range pipe.Pruned {
		if res := p.Generative(); res != "" {
			gaps = append(gaps, generativeGap{res, p.Name, "not available"})
		}
	}
	for _, st := range pipe.Steps {
		ps, ok := pipeline.AsProviderStep(st)
		if !ok {
			if res := pipeline.GenerativeResourceOf(st.Contract()); res != "" {
				gaps = append(gaps, generativeGap{res, st.Name(), "not available"})
			}
			continue
		}
		for _, u := range ps.ProviderUses(ctx) {
			if u.Resource == pipeline.ResourceEmbedding {
				continue
			}
			switch {
			case u.Stub:
				gaps = append(gaps, generativeGap{u.Resource, st.Name(), "is the stub backend"})
			case !u.Usable:
				gaps = append(gaps, generativeGap{u.Resource, st.Name(), "not available"})
			}
		}
	}
	return gaps
}
