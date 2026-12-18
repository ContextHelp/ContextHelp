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
// retries the earlier runs used. The same update counts the replay on
// the job (replay_count): once per accepted replay, never for a replay
// that moved nothing; ReplayTotal sums the counts over every job.
func JobReplayConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	h := &jobReplayHarness{jobRetryHarness{t: t, jobs: drv.Jobs()}}
	t.Run("replay requeues a failed job with fresh retries", h.replayFailed)
	t.Run("replay leaves pending running completed cancelled", h.replayRefusesNonFailed)
	t.Run("replay of a missing job moves nothing", h.replayMissing)
	t.Run("concurrent replays move the job once", h.replayConcurrent)
	t.Run("a re-run that fails may be replayed again", h.replayOncePerFailure)
	t.Run("replay total sums every job's replays", h.replayTotal)
	t.Run("replay and retry stamp the caller's admission scope", h.rerunStampsScope)
}

func (h *jobReplayHarness) scope(id string) string {
	h.t.Helper()
	j, err := h.jobs.Get(context.Background(), id)
	if err != nil {
		h.t.Fatalf("Get %s: %v", id, err)
	}
	return j.AdmissionScope
}

// rerunStampsScope: a replay or a retry records the scope it was
// admitted under on the job, a job created with none included, so the
// re-run counts toward the caller's pending share; an empty scope keeps
// the stored one.
func (h *jobReplayHarness) rerunStampsScope(*testing.T) {
	ctx := context.Background()
	h.failed("rp-scope")
	if got := h.scope("rp-scope"); got != "" {
		h.t.Fatalf("new job scope = %q, want none", got)
	}
	if moved, err := h.jobs.Replay(ctx, "rp-scope", "principal:prn_a"); err != nil || !moved {
		h.t.Fatalf("Replay = %v, %v", moved, err)
	}
	if got := h.scope("rp-scope"); got != "principal:prn_a" {
		h.t.Fatalf("scope after replay = %q", got)
	}
	h.acquire("rp-scope")
	h.must(h.jobs.Complete(ctx, "rp-scope", ""))

	h.mk("rt-scope", 2)
	h.acquire("rt-scope")
	h.must(h.jobs.Fail(ctx, "rt-scope", "boom"))
	h.must(h.jobs.Retry(ctx, "rt-scope", "owner"))
	if got := h.scope("rt-scope"); got != "owner" {
		h.t.Fatalf("scope after retry = %q", got)
	}
	h.acquire("rt-scope")
	h.must(h.jobs.Fail(ctx, "rt-scope", "boom again"))
	h.must(h.jobs.Retry(ctx, "rt-scope", ""))
	if got := h.scope("rt-scope"); got != "owner" {
		h.t.Fatalf("scope after a retry with none = %q, want the stored one", got)
	}
}

type jobReplayHarness struct{ jobRetryHarness }

func (h *jobReplayHarness) replay(id string) bool {
	h.t.Helper()
	moved, err := h.jobs.Replay(context.Background(), id, "")
	if err != nil {
		h.t.Fatalf("Replay %s: %v", id, err)
	}
	return moved
}

// replays is job id's replay_count as Get reads it.
func (h *jobReplayHarness) replays(id string) int {
	h.t.Helper()
	j, err := h.jobs.Get(context.Background(), id)
	if err != nil {
		h.t.Fatalf("Get %s: %v", id, err)
	}
	return j.ReplayCount
}

// failed creates job id and runs it to a failure with every retry used.
func (h *jobReplayHarness) failed(id string) {
	h.t.Helper()
	ctx := context.Background()
	h.mk(id, 1)
	h.acquire(id)
	h.must(h.jobs.Fail(ctx, id, "boom"))
	h.must(h.jobs.Retry(ctx, id, ""))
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
	if j.ReplayCount != 1 {
		h.t.Errorf("replay_count after one accepted replay = %d, want 1", j.ReplayCount)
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
	for _, id := range []string{"rp-pending", "rp-cancel"} {
		if n := h.replays(id); n != 0 {
			h.t.Errorf("%s replay_count = %d after replays that moved nothing, want 0", id, n)
		}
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
			ok, err := h.jobs.Replay(context.Background(), "rp-race", "")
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
	if c := h.replays("rp-race"); c != 1 {
		h.t.Errorf("replay_count after %d concurrent replays = %d, want 1", n, c)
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
	if n := h.replays("rp-again"); n != 2 {
		h.t.Errorf("replay_count after two accepted replays = %d, want 2", n)
	}
	h.must(h.jobs.Cancel(ctx, "rp-again"))
}

// replayTotal measures a delta, so it holds whatever jobs the store
// already has: two accepted replays of one job add 2, a replay that
// moved nothing adds 0.
func (h *jobReplayHarness) replayTotal(*testing.T) {
	ctx := context.Background()
	total := func() int {
		h.t.Helper()
		n, err := h.jobs.ReplayTotal(ctx)
		if err != nil {
			h.t.Fatalf("ReplayTotal: %v", err)
		}
		return n
	}
	before := total()
	h.failed("rp-total")
	h.replay("rp-total")
	h.replay("rp-total") // pending: moves nothing
	h.acquire("rp-total")
	h.must(h.jobs.Fail(ctx, "rp-total", "again"))
	h.replay("rp-total")
	if got := total() - before; got != 2 {
		h.t.Errorf("ReplayTotal grew by %d, want 2", got)
	}
	h.must(h.jobs.Cancel(ctx, "rp-total"))
}
