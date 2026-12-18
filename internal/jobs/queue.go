package jobs

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// ErrPipelineNotFound is returned when an enqueue request references an
// unknown pipeline name.
var ErrPipelineNotFound = errors.New("pipeline not found")

// PipelineValidator checks whether a pipeline name is known.
// Return nil if the pipeline exists, or an error otherwise.
type PipelineValidator func(name string) error

// Queue wraps storage.JobStore with queue semantics.
type Queue struct {
	store            storage.JobStore
	validatePipeline PipelineValidator
	now              func() time.Time
}

// NewQueue creates a job queue backed by the given job store.
func NewQueue(store storage.JobStore) *Queue {
	return &Queue{store: store, now: time.Now}
}

// SetClock replaces the clock the queue decides which jobs are due by
// and stamps retry waits from (default time.Now). Tests drive it.
func (q *Queue) SetClock(now func() time.Time) {
	if now == nil {
		now = time.Now
	}
	q.now = now
}

// Now is the queue's clock.
func (q *Queue) Now() time.Time {
	if q.now == nil {
		return time.Now()
	}
	return q.now()
}

// SetPipelineValidator installs a pre-flight check that rejects enqueue
// requests for unknown pipeline names.
func (q *Queue) SetPipelineValidator(v PipelineValidator) {
	q.validatePipeline = v
}

func (q *Queue) Enqueue(ctx context.Context, job *storage.Job) error {
	if q.validatePipeline != nil {
		if job.Pipeline == "" {
			return fmt.Errorf("enqueue rejected: pipeline is required")
		}
		if err := q.validatePipeline(job.Pipeline); err != nil {
			// Keep the validator's own error in the chain; dropping it
			// hides why the name failed to resolve.
			return fmt.Errorf("%w: %s: %w", ErrPipelineNotFound, job.Pipeline, err)
		}
	}
	if job.Status == "" {
		job.Status = storage.JobPending
	}
	return q.store.Create(ctx, job)
}

// AcquireNext claims the oldest pending job that is due by the queue's
// clock.
func (q *Queue) AcquireNext(ctx context.Context) (*storage.Job, error) {
	return q.store.AcquireNextAt(ctx, q.Now())
}

func (q *Queue) Complete(ctx context.Context, id string, resultID string) error {
	return q.store.Complete(ctx, id, resultID)
}

// Amendment is storage.JobStore.Amendment.
func (q *Queue) Amendment(ctx context.Context, id string) (storage.JobAmendment, int64, error) {
	return q.store.Amendment(ctx, id)
}

// CompleteAmended is storage.JobStore.CompleteAmended.
func (q *Queue) CompleteAmended(ctx context.Context, id, resultID string, seq int64) (bool, error) {
	return q.store.CompleteAmended(ctx, id, resultID, seq)
}

func (q *Queue) Fail(ctx context.Context, id string, errMsg string) error {
	return q.store.Fail(ctx, id, errMsg)
}

// Retry requeues failed job id, stamped with admissionScope (the scope
// key the retry was admitted under; "" keeps the stored one).
func (q *Queue) Retry(ctx context.Context, id, admissionScope string) error {
	// Check max retries before delegating.
	job, err := q.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if job.RetryCount >= job.MaxRetries {
		return fmt.Errorf("job %s: max retries (%d) exceeded: %w", id, job.MaxRetries, storage.ErrJobNotRetryable)
	}
	return q.store.Retry(ctx, id, admissionScope)
}

// Requeue is the worker's retry of the job it holds under claim. It
// returns storage.ErrClaimLost when the job is no longer the caller's.
func (q *Queue) Requeue(ctx context.Context, id, claim string) error {
	return q.store.Requeue(ctx, id, claim)
}

// RequeueAt is Requeue with the job held back until runAfter.
func (q *Queue) RequeueAt(ctx context.Context, id, claim string, runAfter time.Time) error {
	return q.store.RequeueAt(ctx, id, claim, runAfter)
}

// Defer puts the job it holds under claim back to pending until runAfter
// without spending a retry.
func (q *Queue) Defer(ctx context.Context, id, claim string, runAfter time.Time) error {
	return q.store.Defer(ctx, id, claim, runAfter)
}

// Annotate sets job id's log line (its error text) without changing its
// state.
func (q *Queue) Annotate(ctx context.Context, id, note string) error {
	return q.store.Annotate(ctx, id, note)
}

// FailClaimed fails the job only while it runs under claim; storage.ErrClaimLost
// when it no longer does.
func (q *Queue) FailClaimed(ctx context.Context, id, claim, errMsg string) error {
	return q.store.FailClaimed(ctx, id, claim, errMsg)
}

func (q *Queue) Get(ctx context.Context, id string) (*storage.Job, error) {
	return q.store.Get(ctx, id)
}

func (q *Queue) List(ctx context.Context, filter storage.JobFilter) ([]*storage.Job, int, error) {
	return q.store.List(ctx, filter)
}

func (q *Queue) RecoverStale(ctx context.Context, timeoutSeconds int64) (int, error) {
	return q.store.RecoverStale(ctx, timeoutSeconds)
}

func (q *Queue) ExtendLease(ctx context.Context, id, claim string, ttl time.Duration) (bool, error) {
	return q.store.ExtendLease(ctx, id, claim, ttl)
}

func (q *Queue) ReleaseLease(ctx context.Context, id, claim string) error {
	return q.store.ReleaseLease(ctx, id, claim)
}

// Payload is the job payload for content, and the encoding it travels
// in: content that cannot live in a TEXT column (binary) travels as
// base64, flagged by storage.PayloadBase64. Every job that carries
// content takes its Payload and PayloadEncoding from here.
func Payload(content string) (payload, encoding string) {
	if blobref.NeedsBlob(content) {
		return base64.StdEncoding.EncodeToString([]byte(content)), storage.PayloadBase64
	}
	return content, ""
}

// EnqueueIngestJob creates and enqueues an ingest job without requiring callers
// to import internal/storage directly.
func (q *Queue) EnqueueIngestJob(ctx context.Context, jobType, payload, pipeline, source string, maxRetries int) error {
	now := time.Now().Truncate(time.Second)
	payload, encoding := Payload(payload)
	job := &storage.Job{
		ID:              uuid.New().String(),
		Type:            jobType,
		Status:          storage.JobPending,
		Payload:         payload,
		PayloadEncoding: encoding,
		Pipeline:        pipeline,
		Source:          source,
		MaxRetries:      maxRetries,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	return q.Enqueue(ctx, job)
}
