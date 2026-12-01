package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ClaimLinkJobType is the task job type of the claim linker (ADR-087
// section 3): it links the claims of one object to claims of the others.
const ClaimLinkJobType = "claim:link"

// claimLinkMaxRetries bounds automatic retries of a run that errors; the
// pairs a failed run judged are kept, so a retry only does the rest.
const claimLinkMaxRetries = 3

// ClaimLinkPayload is a claim-link job's payload.
type ClaimLinkPayload struct {
	ObjectID string `json:"object_id"`
}

// EnqueueClaimLink enqueues a claim-link job for objectID: when its
// pipeline completes, or when its claims change. The job is idempotent:
// a pair already judged is not judged again.
func (q *Queue) EnqueueClaimLink(ctx context.Context, objectID string) (*storage.Job, error) {
	if objectID == "" {
		return nil, errors.New("enqueue claim link: object ID is required")
	}
	payload, err := json.Marshal(ClaimLinkPayload{ObjectID: objectID})
	if err != nil {
		return nil, fmt.Errorf("enqueue claim link: %w", err)
	}
	return q.EnqueueTask(ctx, ClaimLinkJobType, string(payload), claimLinkMaxRetries)
}

// ClaimLinkModels supplies the models of the linker: the embedder that
// ranks candidates, the language model that judges them, the name of that
// model for the edges' provenance, and notes that say why one is missing.
// A model that does not run on this machine or its private network is not
// supplied (ADR-087: hosted models wait for consent).
type ClaimLinkModels interface {
	ClaimLinkModels(ctx context.Context) (claimlink.Embedder, claimlink.Generator, string, []string)
}

// ClaimLinkObjects reads and writes the objects a claim-link job works
// on; *service.Service implements it through a system context.
type ClaimLinkObjects interface {
	GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error)
	UpdateObject(ctx context.Context, obj *storage.KnowledgeObject) error
}

// ClaimLinker runs claim-link jobs.
type ClaimLinker struct {
	Objects ClaimLinkObjects
	// Driver is the system view of the storage driver.
	Driver storage.StorageDriver
	Models ClaimLinkModels
	// Config returns the current knowledge.claims.link settings.
	Config func() config.ClaimLinkConfig
}

// Handle is the TaskHandler for ClaimLinkJobType. The result summarises
// the run. An unreadable payload fails the job without a retry; an object
// deleted since the job was queued has nothing to link; a run without
// models does nothing and says so.
func (l *ClaimLinker) Handle(ctx context.Context, job *storage.Job) (string, error) {
	var p ClaimLinkPayload
	if err := json.Unmarshal([]byte(job.Payload), &p); err != nil {
		return "", pipeline.Permanent(fmt.Errorf("claim link: decode payload: %w", err))
	}
	msg, _, _, err := l.LinkObject(ctx, p.ObjectID)
	return msg, err
}

// LinkObject links the claims of one object, as the job does. linked is
// false when nothing was linked for want of models; notes then say which.
// An object that is gone or holds no claims has nothing to link and is
// linked.
func (l *ClaimLinker) LinkObject(ctx context.Context, id string) (msg string, linked bool, notes []string, err error) {
	obj, err := l.Objects.GetObject(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return "object gone", true, nil, nil
	}
	if err != nil {
		return "", false, nil, fmt.Errorf("claim link %s: get object: %w", id, err)
	}
	if _, err := claimlink.Reconcile(ctx, l.Driver.Edges(), obj); err != nil {
		return "", false, nil, fmt.Errorf("claim link %s: %w", id, err)
	}
	if len(obj.Claims()) == 0 {
		return "no claims", true, nil, nil
	}
	emb, llm, model, notes := l.Models.ClaimLinkModels(ctx)
	if emb == nil || llm == nil {
		slog.Info("jobs: claim link skipped: no local models", "object", id, "notes", notes)
		return fmt.Sprintf("no models: %v", notes), false, notes, nil
	}
	cfg := l.Config()
	res, err := claimlink.Link(ctx, claimlink.Deps{
		Source: claimlink.NewStoreSource(l.Driver), Embedder: emb, LLM: llm, Model: model,
	}, claimlink.Config{
		CrossLanguageOnly: cfg.CrossLanguageOnly, MaxPairs: cfg.MaxPairs, MaxCalls: cfg.MaxCalls,
		Batch: cfg.Batch, TopK: cfg.TopK, Pool: cfg.Pool, MinCosine: cfg.MinCosine,
		StructureMinCosine: cfg.StructureMinCosine, QuoteCosine: cfg.QuoteCosine, CallTimeout: cfg.CallTimeout,
	}, obj)
	if err != nil {
		return "", false, nil, fmt.Errorf("claim link %s: %w", id, err)
	}
	if err := l.recordTruncation(ctx, id, res); err != nil {
		return "", false, nil, fmt.Errorf("claim link %s: %w", id, err)
	}
	return res.Describe(), true, nil, nil
}

// recordTruncation sets link_truncated on the object when a bound cut the
// run and clears it, setting claims_linked, when a run finishes whole. It writes only a change.
func (l *ClaimLinker) recordTruncation(ctx context.Context, id string, res claimlink.Result) error {
	obj, err := l.Objects.GetObject(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	had, _ := obj.Metadata[storage.MetaLinkTruncated].(bool)
	left, _ := obj.Metadata[storage.MetaLinkPairsLeft].(float64)
	linked, _ := obj.Metadata[storage.MetaClaimsLinked].(bool)
	if had == res.Truncated && linked == !res.Truncated && (!res.Truncated || int(left) == res.PairsLeft) {
		return nil
	}
	if obj.Metadata == nil {
		obj.Metadata = map[string]any{}
	}
	if res.Truncated {
		obj.Metadata[storage.MetaLinkTruncated] = true
		obj.Metadata[storage.MetaLinkPairsLeft] = res.PairsLeft
		delete(obj.Metadata, storage.MetaClaimsLinked)
	} else {
		obj.Metadata[storage.MetaClaimsLinked] = true
		delete(obj.Metadata, storage.MetaLinkTruncated)
		delete(obj.Metadata, storage.MetaLinkPairsLeft)
	}
	obj.UpdatedAt = time.Now().UTC().Truncate(time.Second)
	return l.Objects.UpdateObject(ctx, obj)
}

// enqueueClaimLink queues the claim-link job of an object whose pipeline
// has just completed, when it holds claims and this pool runs the job.
// Linking is derived data: a failure is logged, never fails the ingest.
func (p *WorkerPool) enqueueClaimLink(ctx context.Context, obj *storage.KnowledgeObject) {
	if _, ok := p.handlers[ClaimLinkJobType]; !ok || len(obj.Claims()) == 0 {
		return
	}
	if _, err := p.queue.EnqueueClaimLink(ctx, obj.ID); err != nil {
		slog.Warn("jobs: claim link not queued", "object", obj.ID, "err", err)
	}
}
