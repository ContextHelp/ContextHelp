package service

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replayReq is one keyed capture; Force isolates key replay from
// content dedupe.
var replayReq = AnalyzeRequest{
	Content: "capture once", Type: "text", Source: "cli",
	IdempotencyKey: "replay-key", Force: true,
}

// countEnqueued counts the job-enqueued events published from here on.
func countEnqueued(t *testing.T, svc *Service) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	un := svc.Bus.Subscribe(string(events.TopicJobEnqueued), func(context.Context, kitbus.Event) error {
		n.Add(1)
		return nil
	})
	t.Cleanup(un)
	return &n
}

// runToFailure claims job id and fails it, as a worker out of retries does.
func runToFailure(t *testing.T, svc *Service, id string) {
	t.Helper()
	ctx := context.Background()
	j, err := svc.Queue.AcquireNext(ctx)
	require.NoError(t, err)
	require.NotNil(t, j)
	require.Equal(t, id, j.ID)
	require.NoError(t, svc.Queue.FailClaimed(ctx, id, j.Claim, "boom"))
}

func jobStatus(t *testing.T, svc *Service, id string) storage.JobStatus {
	t.Helper()
	j, err := svc.GetJob(ownerCtx(), id)
	require.NoError(t, err)
	return j.Status
}

// A replayed key whose job failed re-runs that job: the answer is the
// same job ID (keys are unique per principal, so the re-run is the same
// row), now pending, and one enqueue is published. No second job.
func TestAnalyzeReplayOfFailedJobReruns(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)
	enq := countEnqueued(t, svc)

	again, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	assert.Equal(t, first.JobID, again.JobID, "a replay answers the same job")
	assert.True(t, again.Replayed, "a re-run is still a replay: nothing new is minted")
	assert.Equal(t, storage.JobPending, jobStatus(t, svc, first.JobID))
	assert.Eventually(t, func() bool { return enq.Load() == 1 }, time.Second, 5*time.Millisecond)

	_, total, err := svc.ListJobs(ctx, storage.JobFilter{})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "the re-run is not a second job")
}

// A replay of a pending, running or completed job answers it unchanged
// and enqueues nothing.
func TestAnalyzeReplayOfLiveOrDoneJobUnchanged(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	id := first.JobID
	enq := countEnqueued(t, svc)

	replay := func(want storage.JobStatus) {
		t.Helper()
		res, err := svc.AnalyzeSubmission(ctx, replayReq)
		require.NoError(t, err)
		assert.Equal(t, id, res.JobID)
		assert.True(t, res.Replayed)
		assert.Equal(t, want, jobStatus(t, svc, id))
	}
	replay(storage.JobPending)
	j, err := svc.Queue.AcquireNext(context.Background())
	require.NoError(t, err)
	replay(storage.JobRunning)
	require.NoError(t, svc.Queue.Complete(context.Background(), j.ID, "res"))
	replay(storage.JobCompleted)
	assert.Never(t, func() bool { return enq.Load() != 0 }, 50*time.Millisecond, 5*time.Millisecond)
}

// Concurrent replays of one failed job's key enqueue exactly one run:
// every caller is answered the same job, one enqueue is published and
// one run is in flight.
func TestAnalyzeConcurrentReplaysOfFailedJobRerunOnce(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)
	enq := countEnqueued(t, svc)

	const n = 16
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			res, err := svc.AnalyzeSubmission(ownerCtx(), replayReq)
			ids[i], errs[i] = res.JobID, err
		}()
	}
	close(start)
	wg.Wait()
	for i := range n {
		require.NoError(t, errs[i])
		assert.Equal(t, first.JobID, ids[i])
	}
	assert.Eventually(t, func() bool { return enq.Load() == 1 }, time.Second, 5*time.Millisecond)
	assert.Never(t, func() bool { return enq.Load() > 1 }, 50*time.Millisecond, 5*time.Millisecond)

	j, err := svc.Queue.AcquireNext(context.Background())
	require.NoError(t, err)
	require.NotNil(t, j)
	next, err := svc.Queue.AcquireNext(context.Background())
	require.NoError(t, err)
	assert.Nil(t, next, "never two runs in flight")
}

// Once per failure: a re-run that fails again is re-run by a later replay.
func TestAnalyzeReplayRerunsAgainAfterSecondFailure(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)
	_, err = svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)

	again, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	assert.Equal(t, first.JobID, again.JobID)
	assert.Equal(t, storage.JobPending, jobStatus(t, svc, first.JobID))
}

// The bare Enqueue surface re-runs a failed job on replay the same way.
func TestEnqueueReplayOfFailedJobReruns(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	req := AnalyzeRequest{Content: "enqueue once", Type: "text", Source: "cli", IdempotencyKey: "replay-enq"}
	id, err := svc.Enqueue(ctx, req)
	require.NoError(t, err)
	runToFailure(t, svc, id)

	again, err := svc.Enqueue(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, id, again)
	assert.Equal(t, storage.JobPending, jobStatus(t, svc, id))
}

// replays is job id's replay_count as the job detail reads it.
func replays(t *testing.T, svc *Service, id string) int {
	t.Helper()
	j, err := svc.GetJob(ownerCtx(), id)
	require.NoError(t, err)
	return j.ReplayCount
}

// statsReplays is the jobs replay counter Stats exports.
func statsReplays(t *testing.T, svc *Service) int {
	t.Helper()
	st, err := svc.Stats(ownerCtx(), StatsRequest{})
	require.NoError(t, err)
	return st.Jobs.Replays
}

// Each accepted replay counts once on the job and in the Stats counter;
// a replay answered with a pending, running or completed job counts
// nothing.
func TestReplayCountsOncePerAcceptedReplay(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	id := first.JobID
	assert.Equal(t, 0, replays(t, svc, id))

	_, err = svc.AnalyzeSubmission(ctx, replayReq) // pending
	require.NoError(t, err)
	assert.Equal(t, 0, replays(t, svc, id), "replay of a pending job counted")

	runToFailure(t, svc, id)
	_, err = svc.AnalyzeSubmission(ctx, replayReq) // failed -> pending
	require.NoError(t, err)
	assert.Equal(t, 1, replays(t, svc, id))

	j, err := svc.Queue.AcquireNext(context.Background())
	require.NoError(t, err)
	_, err = svc.AnalyzeSubmission(ctx, replayReq) // running
	require.NoError(t, err)
	require.NoError(t, svc.Queue.Complete(context.Background(), j.ID, "res"))
	_, err = svc.AnalyzeSubmission(ctx, replayReq) // completed
	require.NoError(t, err)
	assert.Equal(t, 1, replays(t, svc, id), "replay of a running or completed job counted")
	assert.Equal(t, 1, statsReplays(t, svc))
}

// 16 concurrent replays of one failed job count one replay.
func TestConcurrentReplaysCountOnce(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)

	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.AnalyzeSubmission(ownerCtx(), replayReq)
			assert.NoError(t, err)
		}()
	}
	close(start)
	wg.Wait()
	assert.Equal(t, 1, replays(t, svc, first.JobID))
	assert.Equal(t, 1, statsReplays(t, svc))
}

// The re-run is logged with the job's replay count, so heavy replaying
// shows in the logs.
func TestReplayLogsReplayCount(t *testing.T) {
	var logs lockedLog
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	svc := newTestService(t)
	ctx := ownerCtx()
	first, err := svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)
	_, err = svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)
	runToFailure(t, svc, first.JobID)
	_, err = svc.AnalyzeSubmission(ctx, replayReq)
	require.NoError(t, err)

	out := logs.String()
	assert.Contains(t, out, "job="+first.JobID)
	assert.Contains(t, out, "replay_count=2", "logs:\n%s", out)
}
