package migrate

// Repair: an object written without a vector it should have (the model's
// call failed, or the row could not be stored) is embedded again later by a
// migration job naming the objects (Request.Objects). The job's payload is
// the whole record, so it survives restarts, and failures join the model's
// pending job.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	// repairDelay is the wait before the first repair run; it grows
	// fourfold per run that embeds nothing, up to repairMaxDelay.
	repairDelay    = time.Minute
	repairMaxDelay = 6 * time.Hour
	// repairMaxTries is how many tries of its own may leave an object
	// without a vector before it is given up.
	repairMaxTries = 8
	// repairStopAfter ends a run at that many failures in a row: the
	// provider is down, and the rest waits for the next run.
	repairStopAfter = 3
	// repairSwaps bounds the attempts to join a pending job that others
	// are writing too; past them another job is queued.
	repairSwaps = 10
	// repairJobRetries covers a run that could not start or queue the rest.
	repairJobRetries = 3
)

// queueMu serialises the read and rewrite of a pending repair job.
var queueMu sync.Mutex

// QueueRepair queues objectID to be embedded again under the models draft
// is left without: those whose call failed (draft.Unembedded) and, when
// storing the vectors failed (stored), those of the vectors. With neither
// it does nothing. The object is written whatever happens here, so a
// failure to queue is logged. An encrypted capture is not queued: its
// vectors come from the plaintext, which a repair does not have.
func QueueRepair(ctx context.Context, jobs storage.JobStore, objectID string, draft *storage.KnowledgeObject, stored error) {
	models := slices.Clone(draft.Unembedded)
	if stored != nil {
		for _, v := range draft.Vectors {
			models = append(models, v.ModelID)
		}
	}
	slices.Sort(models)
	if draft.Encrypted && len(models) > 0 {
		slog.Warn("embeddings repair: encrypted capture left without a vector; it cannot be embedded again",
			"object", objectID, "models", slices.Compact(models))
		return
	}
	for _, id := range slices.Compact(models) {
		req := Request{ModelID: id, Objects: []string{objectID}}
		if err := enqueueRepair(context.WithoutCancel(ctx), jobs, req); err != nil {
			slog.Warn("embeddings repair: not queued; `ctxt embeddings migrate` embeds the object",
				"model_id", id, "object", objectID, "err", err)
		}
	}
}

// pendingRepairs returns the repair jobs in status with their requests.
func pendingRepairs(ctx context.Context, jobs storage.JobStore, status storage.JobStatus) (map[*storage.Job]Request, error) {
	list, _, err := jobs.List(ctx, storage.JobFilter{Type: JobType, Status: status})
	if err != nil {
		return nil, err
	}
	out := map[*storage.Job]Request{}
	for _, j := range list {
		if req, err := Decode(j.Payload); err == nil && len(req.Objects) > 0 {
			out[j] = req
		}
	}
	return out, nil
}

// enqueueRepair adds req's objects to the model's pending repair job, or
// creates that job, delayed by req.Attempt. A job joined by a later attempt
// takes that attempt's delay, so that what is queued meanwhile never starts
// the delays again.
func enqueueRepair(ctx context.Context, jobs storage.JobStore, req Request) error {
	return enqueue(ctx, jobs, req, delay(req.Attempt))
}

// enqueue is enqueueRepair with the wait before a job it creates. Without a
// wait it joins no job that is already waiting out failed runs: objects that
// never failed are not held back by hours for others that did.
func enqueue(ctx context.Context, jobs storage.JobStore, req Request, wait time.Duration) error {
	queueMu.Lock()
	defer queueMu.Unlock()

	now := time.Now().Truncate(time.Second)
	after := now.Add(wait)
	for range repairSwaps {
		pending, err := pendingRepairs(ctx, jobs, storage.JobPending)
		if err != nil {
			return err
		}
		var job *storage.Job
		var have Request
		for j, r := range pending {
			if wait == 0 && r.Attempt > 0 {
				continue
			}
			if r.ModelID == req.ModelID && (job == nil || r.Attempt > have.Attempt) {
				job, have = j, r
			}
		}
		if job == nil {
			break
		}
		var later *time.Time
		if req.Attempt > have.Attempt {
			have.Attempt, later = req.Attempt, &after
		}
		merge(&have, req)
		payload, err := have.Encode()
		if err != nil {
			return err
		}
		// Written over the payload just read only: another process may
		// have added to it, or a worker claimed the job.
		ok, err := jobs.SwapPendingPayload(ctx, job.ID, job.Payload, payload, later)
		if err != nil || ok {
			return err
		}
	}
	payload, err := req.Encode()
	if err != nil {
		return err
	}
	return jobs.Create(ctx, &storage.Job{
		ID: uuid.NewString(), Type: JobType, Status: storage.JobPending, Payload: payload,
		MaxRetries: repairJobRetries, CreatedAt: now, UpdatedAt: now, RunAfter: &after,
	})
}

// merge adds add's objects, with their tries, to into.
func merge(into *Request, add Request) {
	have := make(map[string]bool, len(into.Objects))
	for _, id := range into.Objects {
		have[id] = true
	}
	for _, id := range add.Objects {
		if !have[id] {
			into.Objects = append(into.Objects, id)
		}
		if n := add.Tries[id]; n > into.Tries[id] {
			if into.Tries == nil {
				into.Tries = map[string]int{}
			}
			into.Tries[id] = n
		}
	}
}

func delay(attempt int) time.Duration {
	d := repairDelay
	for i := 0; i < attempt && d < repairMaxDelay; i++ {
		d *= 4
	}
	return min(d, repairMaxDelay)
}

// Waiting counts, per model, the objects queued for repair.
func Waiting(ctx context.Context, jobs storage.JobStore) (map[string]int, error) {
	seen := map[string]map[string]bool{}
	for _, status := range []storage.JobStatus{storage.JobPending, storage.JobRunning} {
		repairs, err := pendingRepairs(ctx, jobs, status)
		if err != nil {
			return nil, fmt.Errorf("embeddings repair jobs: %w", err)
		}
		for _, req := range repairs {
			if seen[req.ModelID] == nil {
				seen[req.ModelID] = map[string]bool{}
			}
			for _, id := range req.Objects {
				seen[req.ModelID][id] = true
			}
		}
	}
	out := make(map[string]int, len(seen))
	for model, ids := range seen {
		out[model] = len(ids)
	}
	return out, nil
}

// repair embeds req's objects as a migration does and queues what is left.
// It reports no upgrade status and publishes no events: it is upkeep, not
// an operator's migration.
func (r *Runner) repair(ctx context.Context, jobID string, req Request) (Result, error) {
	// A repair never waits for the runner on a pool worker: the job goes
	// back to the queue.
	if !r.tryAcquire() {
		return Result{}, &pipeline.DeferredError{Until: time.Now().Add(repairDelay)}
	}
	defer r.release()
	x, err := r.prepare(ctx, jobID, req)
	if err != nil {
		return Result{}, err
	}
	x.res.Total = len(req.Objects)
	step := steps.NewEmbeddingGenerator(only(x.model), &meteredResolver{inner: r.Resolver, calls: x.calls},
		steps.WithMaskedVariant(r.Masked))

	var failedIDs, untried []string
	inARow, yielded := 0, false
	for i, id := range req.Objects {
		yielded = r.migrations.Load() > 0
		if yielded || inARow >= repairStopAfter {
			untried = req.Objects[i:]
			break
		}
		o, oerr := x.repairOne(ctx, step, id)
		if ctx.Err() != nil {
			return x.res, interruption(ctx)
		}
		x.count(id, o, oerr)
		switch o {
		case failed:
			failedIDs = append(failedIDs, id)
			inARow++
		case embedded:
			inARow = 0
		}
	}

	// Untried objects go first next time, so that a few that always fail
	// do not starve them.
	left := Request{ModelID: req.ModelID, RateLimit: req.RateLimit, Tries: map[string]int{}}
	// down: the run got through its turn and embedded nothing.
	down := x.res.Embedded == 0 && !yielded
	switch {
	case down:
		left.Attempt = req.Attempt + 1
	case x.res.Embedded == 0:
		left.Attempt = req.Attempt
	}
	var givenUp []string
	for i, id := range slices.Concat(untried, failedIDs) {
		tries := req.Tries[id]
		if i >= len(untried) {
			tries++
		}
		if tries >= repairMaxTries {
			givenUp = append(givenUp, id)
			continue
		}
		left.Objects = append(left.Objects, id)
		if tries > 0 {
			left.Tries[id] = tries
		}
	}
	if len(givenUp) > 0 {
		x.res.GivenUp = len(givenUp)
		slog.Warn("embeddings repair: gave up; run `ctxt embeddings migrate --to <model_id>` once the provider answers",
			"model_id", req.ModelID, "objects", len(givenUp), "first", givenUp[:min(len(givenUp), maxFailedObjects)])
	}
	if len(left.Objects) > 0 {
		if err := enqueueRepair(ctx, r.Jobs, left); err != nil {
			return x.res, fmt.Errorf("queue %d objects again: %w", len(left.Objects), err)
		}
	}
	return x.res, nil
}

// repairOne embeds id unless it has its vectors already.
func (x *run) repairOne(ctx context.Context, step *steps.EmbeddingGenerator, id string) (outcome, error) {
	done, err := x.hasVectors(ctx, id)
	switch {
	case err != nil:
		return failed, err
	case done:
		return skipped, nil
	}
	o, err := x.embedOne(ctx, step, id)
	// The raw row may be stored while the masked call failed.
	if o == embedded && x.calls.err() != nil {
		return failed, x.calls.err()
	}
	return o, err
}

// hasVectors reports whether there is nothing for a repair to write to id:
// its rows embed the current text, the masked one included where the
// variant applies, or the object is gone or encrypted since it was queued.
func (x *run) hasVectors(ctx context.Context, id string) (bool, error) {
	obj, err := x.Objects.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, storage.ErrNotFound) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("load object %s: %w", id, err)
	}
	if obj.Encrypted {
		return true, nil
	}
	rows, err := x.Store.Get(ctx, id, x.model.ModelID)
	if err != nil {
		return false, fmt.Errorf("read vectors of %s: %w", id, err)
	}
	var raw, masked bool
	for _, v := range rows {
		if v.EffectiveVariant() == storage.EmbeddingVariantMasked {
			masked = true
		} else {
			raw = true
		}
	}
	if !raw || stale(obj, rows) {
		return false, nil
	}
	if masked || !x.Masked {
		return true, nil
	}
	m := projection.MaskedEmbeddingText(obj)
	return m == "" || m == projection.EmbeddingText(obj), nil
}

// stale reports whether one of vectors embeds a text obj no longer gives
// its variant.
func stale(obj *storage.KnowledgeObject, vectors []storage.ObjectVector) bool {
	raw := projection.EmbeddingText(obj)
	for _, v := range vectors {
		want := raw
		if v.EffectiveVariant() == storage.EmbeddingVariantMasked {
			want = projection.MaskedEmbeddingText(obj)
		}
		if want == "" || v.Text != want {
			return true
		}
	}
	return false
}

// clearVectors deletes id's rows under the target: Put replaces a model's
// rows and stores no zero vector.
func (x *run) clearVectors(ctx context.Context, id string) error {
	err := x.Store.Put(ctx, id, []storage.ObjectVector{{ModelID: x.model.ModelID, Vector: make([]float32, x.model.Dimension)}})
	if err != nil {
		return fmt.Errorf("delete stale vectors: %w", err)
	}
	return nil
}

var errChanged = errors.New("object changed while it was embedded")

// verify rereads id after its vectors were stored. A write that landed
// during the model call leaves vectors of a text the object no longer
// holds, a now masked one included: they are deleted and the object counts
// as failed, to be embedded again.
func (x *run) verify(ctx context.Context, id string, vectors []storage.ObjectVector) (outcome, error) {
	obj, err := x.Objects.Get(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, storage.ErrNotFound) {
		return skipped, x.clearVectors(ctx, id)
	}
	if err != nil {
		return failed, fmt.Errorf("reload object: %w", err)
	}
	if !stale(obj, vectors) {
		return embedded, nil
	}
	if err := x.clearVectors(ctx, id); err != nil {
		return failed, err
	}
	return failed, errChanged
}
