package jobs

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/backoff"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// fakeClock is a settable clock for the queue, the breakers and the
// limiters under test.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// noRetryWait is a backoff policy whose every draw is 0: retries are due
// at once.
func noRetryWait() backoff.Policy {
	p := backoff.JobRetry()
	p.Int63n = func(int64) int64 { return 0 }
	return p
}

// syncPool builds a one-worker pool over a fresh store whose queue reads
// clk; tests drive it with runOne instead of Start.
func syncPool(t *testing.T, clk *fakeClock, pipes pipeline.Registry) (*WorkerPool, *Queue) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	q.SetClock(clk.Now)
	pool := NewWorkerPool(q, pipes, driver, 1, nil, config.JobsConfig{
		PollInterval: 10 * time.Millisecond,
		StaleTimeout: 30 * time.Minute,
		MaxRetries:   3,
		MaxHops:      5,
	})
	return pool, q
}

// TestBackoffWorkerRetryWaits: a run that fails with a transient error
// is retried three times, each retry claimable only once its run_after
// (drawn from [0, 5 s·2^n]) has passed. Pinning the draw to the top shows
// the caps 5 s, 10 s, 20 s; pinning it to the bottom retries at once.
func TestBackoffWorkerRetryWaits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		top   bool
		waits []time.Duration
	}{
		{"top of range", true, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second}},
		{"bottom of range", false, []time.Duration{0, 0, 0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := newFakeClock()
			pipes := pipeline.NewRegistry()
			pipes.Register("test.transient", &pipeline.Pipeline{
				PipelineName: "test.transient",
				Steps:        []pipeline.PipelineStep{&transientStep{}},
			})
			pool, q := syncPool(t, clk, pipes)
			p := backoff.JobRetry()
			p.Int63n = func(n int64) int64 {
				if tc.top {
					return n - 1
				}
				return 0
			}
			pool.SetRetryBackoff(p)
			ctx := context.Background()
			job := makeJob("job-backoff")
			job.Pipeline = "test.transient"
			if err := q.Enqueue(ctx, job); err != nil {
				t.Fatal(err)
			}
			if !pool.runOne(ctx, ctx) {
				t.Fatal("first run not claimed")
			}
			for n, wait := range tc.waits {
				got, _ := q.Get(ctx, job.ID)
				if got.Status != storage.JobPending || got.RetryCount != n+1 {
					t.Fatalf("after failure %d: %s retries %d", n+1, got.Status, got.RetryCount)
				}
				want := clk.Now().Add(wait)
				if got.RunAfter == nil || !got.RunAfter.Equal(want.Truncate(time.Millisecond)) {
					t.Fatalf("retry %d run_after = %v, want %v", n, got.RunAfter, want)
				}
				if wait > 0 {
					clk.Advance(wait - time.Millisecond)
					if pool.runOne(ctx, ctx) {
						t.Fatalf("retry %d started before its run_after", n)
					}
					clk.Advance(time.Millisecond)
				}
				if !pool.runOne(ctx, ctx) {
					t.Fatalf("retry %d not claimed at its run_after", n)
				}
			}
			got, _ := q.Get(ctx, job.ID)
			if got.Status != storage.JobFailed || got.RetryCount != 3 {
				t.Fatalf("final: %s retries %d, want failed 3", got.Status, got.RetryCount)
			}
		})
	}
}
