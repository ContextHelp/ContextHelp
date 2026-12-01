package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// Reprocess: re-run one enrichment step on a stored object
// (POST /api/v1/objects/{id}/reprocess). The step runs as a task job on
// the dpkms host, with that host's providers and configuration, and
// writes its result back to the object.

// ReprocessJobType is the task job type of a reprocess.
const ReprocessJobType = "object:reprocess"

// reprocessMaxRetries bounds automatic retries of a step that errors.
const reprocessMaxRetries = 2

// Steps a reprocess job runs.
const (
	StepStructuredMetadata = "structured_metadata"
	StepEntityExtractor    = "entity_extractor"
	StepTagger             = "tagger"
)

// ReprocessSteps lists every step a reprocess job runs.
var ReprocessSteps = []string{StepStructuredMetadata, StepEntityExtractor, StepTagger}

// ErrUnknownReprocessStep is returned for a step outside ReprocessSteps.
var ErrUnknownReprocessStep = fmt.Errorf("unknown reprocess step; choose from %s", strings.Join(ReprocessSteps, ", "))

// ReprocessPayload is a reprocess job's payload.
type ReprocessPayload struct {
	ObjectID string `json:"object_id"`
	Step     string `json:"step"`
}

// EnqueueReprocess enqueues a reprocess job running step on objectID.
// It does not check that the object exists; the job fails if it doesn't.
func (q *Queue) EnqueueReprocess(ctx context.Context, objectID, step string) (*storage.Job, error) {
	if !slices.Contains(ReprocessSteps, step) {
		return nil, fmt.Errorf("enqueue reprocess %q: %w", step, ErrUnknownReprocessStep)
	}
	if objectID == "" {
		return nil, errors.New("enqueue reprocess: object ID is required")
	}
	payload, err := json.Marshal(ReprocessPayload{ObjectID: objectID, Step: step})
	if err != nil {
		return nil, fmt.Errorf("enqueue reprocess: %w", err)
	}
	return q.EnqueueTask(ctx, ReprocessJobType, string(payload), reprocessMaxRetries)
}

// ReprocessObjects reads and writes the objects a reprocess job works on.
// *service.Service implements it, so an update publishes the usual
// object-updated event.
type ReprocessObjects interface {
	GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error)
	UpdateObject(ctx context.Context, obj *storage.KnowledgeObject) error
}

// MentionWriter is the part of ReprocessObjects a step that produces
// mentions needs: it persists the thin entity rows and the mention edges
// of obj's mentions, the writers of those edges' shared step. A
// ReprocessObjects that does not implement it leaves the edges alone.
// *service.Service implements it.
type MentionWriter interface {
	PersistMentionEdges(ctx context.Context, obj *storage.KnowledgeObject) error
}

// Reprocessor runs reprocess jobs.
type Reprocessor struct {
	Objects ReprocessObjects
	// LLM is the provider the steps use: the dpkms host's configured LLM.
	LLM providers.LLMProvider
}

func (r *Reprocessor) step(name string) (pipeline.PipelineStep, error) {
	switch name {
	case StepStructuredMetadata:
		return steps.NewStructuredMetadataExtractorWithLLM(r.LLM), nil
	case StepEntityExtractor:
		return steps.NewEntityExtractorWithLLM(r.LLM), nil
	case StepTagger:
		return steps.NewTaggerWithLLM(r.LLM), nil
	default:
		return nil, fmt.Errorf("step %q: %w", name, ErrUnknownReprocessStep)
	}
}

// Handle is the TaskHandler for ReprocessJobType. The result is the
// object ID. A payload that can never run (unreadable, an unknown step,
// a missing object) fails the job without a retry.
func (r *Reprocessor) Handle(ctx context.Context, job *storage.Job) (string, error) {
	var p ReprocessPayload
	if err := json.Unmarshal([]byte(job.Payload), &p); err != nil {
		return "", pipeline.Permanent(fmt.Errorf("reprocess: decode payload: %w", err))
	}
	s, err := r.step(p.Step)
	if err != nil {
		return "", pipeline.Permanent(fmt.Errorf("reprocess %s: %w", p.ObjectID, err))
	}
	obj, err := r.Objects.GetObject(ctx, p.ObjectID)
	if errors.Is(err, storage.ErrNotFound) {
		return "", pipeline.Permanent(fmt.Errorf("reprocess %s: %w", p.ObjectID, err))
	}
	if err != nil {
		return "", fmt.Errorf("reprocess %s: get object: %w", p.ObjectID, err)
	}
	if blobref.NeedsBlob(obj.RawContent) {
		// Every reprocess step reads text; binary has none to enrich.
		return obj.ID, nil
	}
	// A graph stored before stamping stays that way: marking it would make its
	// unstamped step nodes foreign.
	legacy := obj.Graph != nil && !obj.Graph.Stamped && len(obj.Graph.Nodes)+len(obj.Graph.Edges) > 0
	// Through RunSteps, so the nodes the step adds are stamped like any run.
	out, err := pipeline.RunSteps(ctx, &pipeline.Pipeline{PipelineName: p.Step, Steps: []pipeline.PipelineStep{s}}, obj)
	if err != nil {
		return "", fmt.Errorf("reprocess %s: %w", p.ObjectID, err)
	}
	if legacy {
		out.Graph.Stamped = false
	}
	out.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	// The step's tags enter storage here: one the rule refuses is dropped
	// and recorded, as on ingest.
	storage.DropInvalidTags(out)
	if err := r.Objects.UpdateObject(ctx, out); err != nil {
		return "", fmt.Errorf("reprocess %s: update object: %w", p.ObjectID, err)
	}
	if p.Step == StepEntityExtractor {
		// The step's mentions are the edges' source of truth (ADR-049):
		// write the rows and edges the ingest worker would have written,
		// with the provenance of the entity_mention nodes the step added.
		if w, ok := r.Objects.(MentionWriter); ok {
			if err := w.PersistMentionEdges(ctx, out); err != nil {
				return "", fmt.Errorf("reprocess %s: mention edges: %w", p.ObjectID, err)
			}
		}
	}
	return out.ID, nil
}
