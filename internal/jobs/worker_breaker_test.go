package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	llmerrors "hop.top/kit/go/ai/llm/errors"

	"github.com/ideacrafterslabs/ctxt/internal/backoff"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// flakyProvider answers provider calls by a script: down fails every
// call; a flap pattern of k successes then 5 failures repeats otherwise.
// It counts the calls that reached it, per job content.
type flakyProvider struct {
	mu      sync.Mutex
	down    bool
	err     error // what a down provider answers; nil: connection refused
	flapK   int   // 0: no flapping
	n       int
	calls   int
	perJob  map[string]int
	runsPer map[string]int
}

func newFlakyProvider() *flakyProvider {
	return &flakyProvider{perJob: map[string]int{}, runsPer: map[string]int{}}
}

func (f *flakyProvider) call(content string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.perJob[content]++
	i := f.n
	f.n++
	if f.down {
		if f.err != nil {
			return f.err
		}
		return errors.New("dial tcp: connection refused")
	}
	if f.flapK > 0 && i%(f.flapK+5) >= f.flapK {
		return errors.New("upstream 503")
	}
	return nil
}

func (f *flakyProvider) run(content string) {
	f.mu.Lock()
	f.runsPer[content]++
	f.mu.Unlock()
}

func (f *flakyProvider) set(down bool) {
	f.mu.Lock()
	f.down = down
	f.mu.Unlock()
}

func (f *flakyProvider) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// providerLLM adapts flakyProvider to an LLM.
type providerLLM struct{ f *flakyProvider }

func (p providerLLM) Name() string { return "flaky" }
func (p providerLLM) Generate(ctx context.Context, _ string) (string, error) {
	content, _ := ctx.Value(contentKey{}).(string)
	if err := p.f.call(content); err != nil {
		return "", err
	}
	return "summary", nil
}

type contentKey struct{}

// llmCallsPerRun is how many LLM calls one run of the test LLM step makes.
const llmCallsPerRun = 8

// llmStep calls the LLM llmCallsPerRun times and, like every LLM step,
// swallows a failed call (degrade, don't fail).
type llmStep struct {
	pipeline.BaseContract
	llm providers.LLMProvider
	f   *flakyProvider
}

func newLLMStep(f *flakyProvider) *llmStep {
	return &llmStep{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{Resources: []string{pipeline.ResourceLLM}}),
		llm:          providers.Recorded(providerLLM{f}),
		f:            f,
	}
}

func (s *llmStep) Name() string { return "test_llm" }
func (s *llmStep) Run(ctx context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	s.f.run(d.RawContent)
	ctx = context.WithValue(ctx, contentKey{}, d.RawContent)
	for i := 0; i < llmCallsPerRun; i++ {
		_, _ = s.llm.Generate(ctx, "summarise")
	}
	return d, nil
}

// embedCallsPerRun is how many embedder calls one run of the test embed
// step makes when none fails.
const embedCallsPerRun = 2

// embedStep embeds through the guarded embedder; a failure ends the run.
type embedStep struct {
	pipeline.BaseContract
	f *flakyProvider
}

func newEmbedStep(f *flakyProvider) *embedStep {
	return &embedStep{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{Resources: []string{pipeline.ResourceEmbedding}}),
		f:            f,
	}
}

func (s *embedStep) Name() string { return "test_embed" }
func (s *embedStep) Run(ctx context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	s.f.run(d.RawContent)
	for i := 0; i < embedCallsPerRun; i++ {
		if err := providers.GuardEmbed(ctx, func(context.Context) error { return s.f.call(d.RawContent) }); err != nil {
			return nil, fmt.Errorf("embed: %w", err)
		}
	}
	return d, nil
}

// breakerRig is a one-worker pool with provider breakers on a fake clock.
type breakerRig struct {
	t    *testing.T
	clk  *fakeClock
	pool *WorkerPool
	q    *Queue
	ids  []string
}

func newBreakerRig(t *testing.T, step pipeline.PipelineStep, jobs int, top bool) *breakerRig {
	t.Helper()
	clk := newFakeClock()
	pipes := pipeline.NewRegistry()
	pipes.Register("test.provider", &pipeline.Pipeline{PipelineName: "test.provider", Steps: []pipeline.PipelineStep{step}})
	pool, q := syncPool(t, clk, pipes)
	br := providers.NewBreakers(providers.BreakersOptions{Clock: clk})
	t.Cleanup(br.Close)
	pool.SetProviderBreakers(br)
	pol := backoff.JobRetry()
	pol.Int63n = func(n int64) int64 {
		if top {
			return n - 1
		}
		return 0
	}
	pool.SetRetryBackoff(pol)
	r := &breakerRig{t: t, clk: clk, pool: pool, q: q}
	ctx := context.Background()
	for i := 0; i < jobs; i++ {
		job := makeJob(fmt.Sprintf("job-%02d", i))
		job.Payload = fmt.Sprintf("distinct content %02d", i)
		job.Pipeline = "test.provider"
		job.CreatedAt = job.CreatedAt.Add(time.Duration(i) * time.Second)
		if err := q.Enqueue(ctx, job); err != nil {
			t.Fatal(err)
		}
		r.ids = append(r.ids, job.ID)
	}
	return r
}

// drain runs every job due now.
func (r *breakerRig) drain() {
	ctx := context.Background()
	for i := 0; i < 10_000 && r.pool.runOne(ctx, ctx); i++ {
	}
}

func (r *breakerRig) jobs() []*storage.Job {
	var out []*storage.Job
	for _, id := range r.ids {
		j, err := r.q.Get(context.Background(), id)
		if err != nil {
			r.t.Fatal(err)
		}
		out = append(out, j)
	}
	return out
}

func (r *breakerRig) byStatus() map[storage.JobStatus]int {
	m := map[storage.JobStatus]int{}
	for _, j := range r.jobs() {
		m[j.Status]++
	}
	return m
}

// retriesSpent is the retry count summed over every job.
func (r *breakerRig) retriesSpent() int {
	n := 0
	for _, j := range r.jobs() {
		n += j.RetryCount
	}
	return n
}

// noRetrySpent fails the test when any job spent a retry.
func (r *breakerRig) noRetrySpent() {
	r.t.Helper()
	for _, j := range r.jobs() {
		if j.RetryCount != 0 {
			r.t.Fatalf("%s spent a retry", j.ID)
		}
	}
}

// checkLLMOutageStart checks the jobs once the LLM breaker opened at t0:
// a completed job carries the degraded log line, a pending one waits
// for the cooldown end.
func (r *breakerRig) checkLLMOutageStart(t0 time.Time) {
	r.t.Helper()
	want := fmt.Sprintf("llm unavailable: %d calls refused or failed; enrichment incomplete", llmCallsPerRun)
	for _, j := range r.jobs() {
		switch j.Status {
		case storage.JobCompleted:
			if j.Error != want {
				r.t.Fatalf("degraded job log = %q, want %q", j.Error, want)
			}
		case storage.JobPending:
			if j.RunAfter == nil || !j.RunAfter.Equal(t0.Add(30*time.Second)) {
				r.t.Fatalf("%s deferred until %v, want the cooldown end", j.ID, j.RunAfter)
			}
		}
	}
}

// embedderOutageSplit checks the jobs once the embedder breaker opened
// at t0 and counts them: spent, the runs that failed (one call, a retry
// spent, waiting at least the backoff delay); deferred, the jobs not
// started (no call, no retry); opened, the run that opened the breaker
// and waits for the cooldown end.
func (r *breakerRig) embedderOutageSplit(f *flakyProvider, t0 time.Time) (spent, deferred, opened int) {
	r.t.Helper()
	for _, j := range r.jobs() {
		if j.Status != storage.JobPending {
			r.t.Fatalf("%s is %s", j.ID, j.Status)
		}
		switch j.RetryCount {
		case 1:
			spent++
			// The first retry's top-pinned delay is 5 s; the run that
			// opened the breaker also waits for its cooldown.
			if j.RunAfter == nil || j.RunAfter.Before(t0.Add(backoff.JobRetryBase)) {
				r.t.Fatalf("%s run_after %v below the backoff delay", j.ID, j.RunAfter)
			}
			if f.perJob[j.Payload] != 1 {
				r.t.Fatalf("%s made %d calls", j.ID, f.perJob[j.Payload])
			}
			if j.RunAfter.Equal(t0.Add(30 * time.Second)) {
				opened++
			}
		case 0:
			deferred++
			if f.perJob[j.Payload] != 0 {
				r.t.Fatalf("deferred %s made calls", j.ID)
			}
		}
	}
	return spent, deferred, opened
}

// TestProviderBreakerLLMDown: with the LLM failing every call, exactly
// five calls leave the process (the first job's), the breaker opens, the
// first job completes degraded with its log line and no retry spent, and
// every other job is deferred at start without a call. After the 30 s
// cooldown one job probes, fails and completes degraded; once the LLM is
// back, the remaining jobs run in full. No job's retry count changes.
func TestProviderBreakerLLMDown(t *testing.T) {
	f := newFlakyProvider()
	f.set(true)
	r := newBreakerRig(t, newLLMStep(f), 20, true)
	t0 := r.clk.Now()

	r.drain()
	if got := f.total(); got != 5 {
		t.Fatalf("LLM calls that left the process = %d, want 5", got)
	}
	if got := r.byStatus(); got[storage.JobCompleted] != 1 || got[storage.JobPending] != 19 {
		t.Fatalf("after the outage starts: %v", got)
	}
	r.noRetrySpent()
	r.checkLLMOutageStart(t0)
	if c := r.pool.RunCounters(); c.DeferredAtStart != 19 || c.DegradedRuns != 1 {
		t.Fatalf("counters = %+v", c)
	}

	// Cooldown over, LLM still down: one probe job, which completes
	// degraded; the rest wait again.
	r.clk.Advance(30 * time.Second)
	r.drain()
	if got := f.total(); got != 6 {
		t.Fatalf("calls after one probe = %d, want 6", got)
	}
	if got := r.byStatus(); got[storage.JobCompleted] != 2 || got[storage.JobPending] != 18 {
		t.Fatalf("after the failed probe: %v", got)
	}

	// LLM back: the next probe succeeds and every job runs in full.
	f.set(false)
	r.clk.Advance(30 * time.Second)
	r.drain()
	if got := r.byStatus(); got[storage.JobCompleted] != 20 {
		t.Fatalf("after recovery: %v", got)
	}
	if got := f.total(); got != 6+18*llmCallsPerRun {
		t.Fatalf("calls after recovery = %d, want %d", got, 6+18*llmCallsPerRun)
	}
	r.noRetrySpent()
	if c := r.pool.RunCounters(); c.DegradedRuns != 2 {
		t.Fatalf("degraded runs = %d, want 1 + one failed probe", c.DegradedRuns)
	}
}

// TestProviderBreakerLLMKeyRefused: a provider that refuses the key
// (401, 403) or no longer has the model counts as down: five calls open
// the breaker, the run completes degraded with its log line, and the
// other jobs wait for the cooldown instead of completing un-enriched.
func TestProviderBreakerLLMKeyRefused(t *testing.T) {
	for name, err := range map[string]error{
		"401":             llmerrors.NewHTTPStatusError(401, "unauthorized"),
		"403":             llmerrors.NewHTTPStatusError(403, "forbidden"),
		"model not found": llmerrors.NewModel("retired-model", "openai"),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlakyProvider()
			f.set(true)
			f.err = err
			r := newBreakerRig(t, newLLMStep(f), 4, true)
			t0 := r.clk.Now()
			r.drain()
			if got := f.total(); got != 5 {
				t.Fatalf("LLM calls that left the process = %d, want 5", got)
			}
			if got := r.byStatus(); got[storage.JobCompleted] != 1 || got[storage.JobPending] != 3 {
				t.Fatalf("after the key was refused: %v", got)
			}
			r.checkLLMOutageStart(t0)
			if c := r.pool.RunCounters(); c.DegradedRuns != 1 || c.DeferredAtStart != 3 {
				t.Fatalf("counters = %+v", c)
			}
		})
	}
}

// TestProviderRetryAfterFloorsTheRetry: an embedder that answers 429
// with Retry-After 3 min fails the run; its retry waits the provider's
// 3 min, not the 5 s backoff delay, and once the breaker opens it stays
// open that long. A Retry-After of an hour is held to the 10-minute cap.
func TestProviderRetryAfterFloorsTheRetry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		retryAfter time.Duration
		want       time.Duration
	}{
		{"3 min", 3 * time.Minute, 3 * time.Minute},
		{"capped", time.Hour, providers.MaxProviderRetryAfter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFlakyProvider()
			f.set(true)
			f.err = llmerrors.NewRateLimit("openai", tc.retryAfter)
			r := newBreakerRig(t, newEmbedStep(f), 5, true)
			t0 := r.clk.Now()
			r.drain()
			for _, j := range r.jobs() {
				if j.RetryCount == 0 {
					continue
				}
				if j.RunAfter == nil || !j.RunAfter.Equal(t0.Add(tc.want)) {
					t.Fatalf("%s retries at %v, want %v", j.ID, j.RunAfter, t0.Add(tc.want))
				}
			}
			if s := r.pool.breakers.Embedder().Snapshot(); s.State != providers.BreakerOpen || !s.OpenUntil.Equal(t0.Add(tc.want)) {
				t.Fatalf("embedder breaker = %+v, want open until %v", s, t0.Add(tc.want))
			}
		})
	}
}

// TestProviderBreakerEmbedderDown: an embedder failure ends the run and
// spends a retry, waiting at least the backoff delay and at least until
// the breaker half-opens; jobs not started are deferred without a retry;
// a failed probe spends its job's retry.
func TestProviderBreakerEmbedderDown(t *testing.T) {
	f := newFlakyProvider()
	f.set(true)
	r := newBreakerRig(t, newEmbedStep(f), 20, true)
	t0 := r.clk.Now()

	r.drain()
	if got := f.total(); got != 5 {
		t.Fatalf("embedder calls = %d, want 5 (then the breaker opens)", got)
	}
	spent, deferred, opened := r.embedderOutageSplit(f, t0)
	if spent != 5 || deferred != 15 {
		t.Fatalf("spent %d deferred %d, want 5 and 15", spent, deferred)
	}
	// The run that opened the breaker waits for the cooldown, not 5 s.
	if opened != 1 {
		t.Fatalf("runs waiting for the cooldown = %d, want 1", opened)
	}

	// Jobs whose 5 s retry delay passed are still deferred at start: the
	// breaker is open. No retry spent.
	r.clk.Advance(5 * time.Second)
	r.drain()
	if got := f.total(); got != 5 {
		t.Fatalf("calls while open = %d", got)
	}
	if got := r.retriesSpent(); got != 5 {
		t.Fatalf("retries spent while open = %d, want 5", got)
	}

	// Half-open: one probe, it fails and spends one retry.
	r.clk.Set(t0.Add(30 * time.Second))
	r.drain()
	if got := f.total(); got != 6 {
		t.Fatalf("calls after the probe = %d, want 6", got)
	}
	if got := r.retriesSpent(); got != 6 {
		t.Fatalf("retries after a failed probe = %d, want 6", got)
	}
}

// TestProviderBreakerEmbedderDownExhaustsRetries: a job whose every run
// fails on the embedder fails after its third retry, as before.
func TestProviderBreakerEmbedderDownExhaustsRetries(t *testing.T) {
	f := newFlakyProvider()
	f.set(true)
	r := newBreakerRig(t, newEmbedStep(f), 1, true)
	for i := 0; i < 400; i++ {
		r.drain()
		r.clk.Advance(time.Second)
	}
	j := r.jobs()[0]
	if j.Status != storage.JobFailed || j.RetryCount != 3 {
		t.Fatalf("job %s retries %d, want failed after 3", j.Status, j.RetryCount)
	}
	if got := f.perJob[j.Payload]; got > 4 {
		t.Fatalf("calls = %d, want at most 1 + 3", got)
	}
}

// TestProviderBreakerFlappingBound: a provider alternating k successes
// with 5 failures, k in {1, 3, 50}, over two simulated hours with 20
// queued jobs. LLM: every job completes in exactly one run. Embedder:
// per job, calls stay within (1 + 3) runs' worth and retries within 3.
func TestProviderBreakerFlappingBound(t *testing.T) {
	for _, k := range []int{1, 3, 50} {
		t.Run(fmt.Sprintf("llm k=%d", k), func(t *testing.T) {
			f := newFlakyProvider()
			f.flapK = k
			r := newBreakerRig(t, newLLMStep(f), 20, false)
			r.simulate(2 * time.Hour)
			for _, j := range r.jobs() {
				if j.Status != storage.JobCompleted {
					t.Fatalf("%s is %s after 2 h", j.ID, j.Status)
				}
				if runs := f.runsPer[j.Payload]; runs != 1 {
					t.Fatalf("%s ran %d times, want 1", j.ID, runs)
				}
				if calls := f.perJob[j.Payload]; calls > llmCallsPerRun {
					t.Fatalf("%s made %d LLM calls, want at most %d", j.ID, calls, llmCallsPerRun)
				}
				if j.RetryCount != 0 {
					t.Fatalf("%s spent %d retries", j.ID, j.RetryCount)
				}
			}
		})
		t.Run(fmt.Sprintf("embedder k=%d", k), func(t *testing.T) {
			f := newFlakyProvider()
			f.flapK = k
			r := newBreakerRig(t, newEmbedStep(f), 20, false)
			r.simulate(2 * time.Hour)
			for _, j := range r.jobs() {
				if j.Status == storage.JobPending || j.Status == storage.JobRunning {
					t.Fatalf("%s still %s after 2 h", j.ID, j.Status)
				}
				if calls := f.perJob[j.Payload]; calls > 4*embedCallsPerRun {
					t.Fatalf("%s made %d embedder calls, want at most %d", j.ID, calls, 4*embedCallsPerRun)
				}
				if j.RetryCount > 3 {
					t.Fatalf("%s spent %d retries", j.ID, j.RetryCount)
				}
				// Every run after the first was paid for with a retry.
				if runs := f.runsPer[j.Payload]; runs > 1+j.RetryCount {
					t.Fatalf("%s ran %d times on %d retries", j.ID, runs, j.RetryCount)
				}
			}
		})
	}
}

// simulate drains due jobs every simulated second for d.
func (r *breakerRig) simulate(d time.Duration) {
	end := r.clk.Now().Add(d)
	for r.clk.Now().Before(end) {
		r.drain()
		settled := true
		for _, n := range []storage.JobStatus{storage.JobPending, storage.JobRunning} {
			if r.byStatus()[n] > 0 {
				settled = false
			}
		}
		if settled {
			return
		}
		r.clk.Advance(time.Second)
	}
}
