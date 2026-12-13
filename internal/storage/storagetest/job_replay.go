package storagetest

import (
	"context"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobReplayConformance pins JobStore.Replay, the re-run of a failed job
// whose idempotency key a client replayed. One conditional update moves
// the job failed -> pending: concurrent replays of one failed job move it
// exactly once, and a job that is pending, running, completed or
// cancelled is never moved. Each failure allows one replay, whatever the
// retries the earlier runs used.
func JobReplayConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	h := &jobReplayHarness{jobRetryHarness{t: t, jobs: drv.Jobs()}}
	t.Run("replay requeues a failed job with fresh retries", h.replayFailed)
	t.Run("replay leaves pending running completed cancelled", h.replayRefusesNonFailed)
	t.Run("replay of a missing job moves nothing", h.replayMissing)
	t.Run("concurrent replays move the job once", h.replayConcurrent)
	t.Run("a re-run that fails may be replayed again", h.replayOncePerFailure)
}

type jobReplayHarness struct{ jobRetryHarness }

func (h *jobReplayHarness) replay(id string) bool {
	h.t.Helper()
	moved, err := h.jobs.Replay(context.Background(), id)
	if err != nil {
		h.t.Fatalf("Replay %s: %v", id, err)
	}
	return moved
}

// failed creates job id and runs it to a failure with every retry used.
func (h *jobReplayHarness) failed(id string) {
	h.t.Helper()
	ctx := context.Background()
	h.mk(id, 1)
	h.acquire(id)
	h.must(h.jobs.Fail(ctx, id, "boom"))
	h.must(h.jobs.Retry(ctx, id))
	h.acquire(id)
	h.must(h.jobs.Fail(ctx, id, "boom again"))
}

func (h *jobReplayHarness) replayFailed(*testing.T) {
	h.failed("rp-failed")
	if !h.replay("rp-failed") {
		h.t.Fatal("Replay of a failed job moved nothing")
	}
	j, err := h.jobs.Get(context.Background(), "rp-failed")
	if err != nil {
		h.t.Fatal(err)
	}
	if j.Status != storage.JobPending || j.Error != "" || j.RetryCount != 0 || j.Claim != "" || j.StartedAt != nil {
		h.t.Errorf("replayed job: status %q error %q retries %d claim %q started %v; want pending, no error, 0 retries, unclaimed",
			j.Status, j.Error, j.RetryCount, j.Claim, j.StartedAt)
	}
	held := h.acquire("rp-failed")
	h.must(h.jobs.Complete(context.Background(), held.ID, "res"))
}

func (h *jobReplayHarness) replayRefusesNonFailed(*testing.T) {
	ctx := context.Background()
	h.mk("rp-pending", 3)
	if h.replay("rp-pending") {
		h.t.Error("Replay moved a pending job")
	}
	h.acquire("rp-pending")
	if h.replay("rp-pending") {
		h.t.Error("Replay moved a running job")
	}
	if got := h.status("rp-pending"); got != storage.JobRunning {
		h.t.Errorf("running job moved to %q", got)
	}
	h.must(h.jobs.Complete(ctx, "rp-pending", "res"))
	if h.replay("rp-pending") {
		h.t.Error("Replay moved a completed job")
	}
	if got := h.status("rp-pending"); got != storage.JobCompleted {
		h.t.Errorf("completed job moved to %q", got)
	}
	h.mk("rp-cancel", 3)
	h.must(h.jobs.Cancel(ctx, "rp-cancel"))
	if h.replay("rp-cancel") {
		h.t.Error("Replay moved a cancelled job")
	}
}

func (h *jobReplayHarness) replayMissing(*testing.T) {
	if h.replay("rp-nope") {
		h.t.Error("Replay of a missing job reported a move")
	}
}

func (h *jobReplayHarness) replayConcurrent(*testing.T) {
	h.failed("rp-race")
	const n = 16
	var wg sync.WaitGroup
	var mu sync.Mutex
	moved, errs := 0, 0
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ok, err := h.jobs.Replay(context.Background(), "rp-race")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
			}
			if ok {
				moved++
			}
		}()
	}
	close(start)
	wg.Wait()
	if moved != 1 || errs != 0 {
		h.t.Fatalf("%d concurrent replays: %d moved, %d errors; want exactly 1 moved, 0 errors", n, moved, errs)
	}
	held := h.acquire("rp-race")
	if j, err := h.jobs.AcquireNext(context.Background()); err != nil || j != nil {
		h.t.Errorf("second AcquireNext = %+v, %v; want no job in flight", j, err)
	}
	h.must(h.jobs.Complete(context.Background(), held.ID, "res"))
}

func (h *jobReplayHarness) replayOncePerFailure(*testing.T) {
	ctx := context.Background()
	h.failed("rp-again")
	if !h.replay("rp-again") {
		h.t.Fatal("first replay moved nothing")
	}
	if h.replay("rp-again") {
		h.t.Error("second replay moved the job before it failed again")
	}
	h.acquire("rp-again")
	h.must(h.jobs.Fail(ctx, "rp-again", "still broken"))
	if !h.replay("rp-again") {
		h.t.Error("replay after the re-run failed moved nothing")
	}
	h.must(h.jobs.Cancel(ctx, "rp-again"))
}
