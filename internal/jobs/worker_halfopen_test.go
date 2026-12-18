package jobs

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// halfOpenGate holds runs so that every run started together is inside
// its pipeline before any LLM call settles: a run waits in its step
// until all expected runs entered, and an LLM call that left the process
// waits until every entered run has made its first attempt. Each wait
// gives up after a short real-time bound, so a run alone is not held.
type halfOpenGate struct {
	expected  int32
	entered   atomic.Int32
	attempted atomic.Int32
}

const halfOpenGateWait = 200 * time.Millisecond

func waitFor(cond func() bool) {
	deadline := time.Now().Add(halfOpenGateWait)
	for !cond() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
}

// gatedLLM is an LLM that answers once every entered run attempted.
type gatedLLM struct {
	g     *halfOpenGate
	calls *atomic.Int32
}

func (l gatedLLM) Name() string { return "gated" }
func (l gatedLLM) Generate(context.Context, string) (string, error) {
	l.calls.Add(1)
	waitFor(func() bool { return l.g.attempted.Load() >= l.g.entered.Load() })
	return "summary", nil
}

// gatedLLMStep makes llmCallsPerRun guarded LLM calls, swallowing a
// refused one as every LLM step does.
type gatedLLMStep struct {
	pipeline.BaseContract
	g   *halfOpenGate
	llm providers.LLMProvider
}

func (s *gatedLLMStep) Name() string { return "test_gated_llm" }
func (s *gatedLLMStep) Run(ctx context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	s.g.entered.Add(1)
	waitFor(func() bool { return s.g.entered.Load() >= s.g.expected })
	for i := 0; i < llmCallsPerRun; i++ {
		if i == 0 {
			s.g.attempted.Add(1)
		}
		_, _ = s.llm.Generate(ctx, "summarise")
	}
	return d, nil
}

// TestProviderBreakerHalfOpenOneProbe: four workers pick up four jobs
// together while the LLM breaker is half-open. Exactly one run probes;
// the others wait, without spending a retry, instead of starting and
// having their LLM calls refused. None completes degraded, and once the
// probe closed the breaker every job runs in full.
func TestProviderBreakerHalfOpenOneProbe(t *testing.T) {
	const workers = 4
	gate := &halfOpenGate{expected: workers}
	var calls atomic.Int32
	step := &gatedLLMStep{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{Resources: []string{pipeline.ResourceLLM}}),
		g:            gate,
		llm:          providers.Recorded(gatedLLM{g: gate, calls: &calls}),
	}
	r := newBreakerRig(t, step, workers, true)

	// Open the LLM breaker, then let its cooldown pass: half-open.
	f := newFlakyProvider()
	f.set(true)
	down := providers.Recorded(providerLLM{f: f})
	trip := providers.WithRunGuard(context.Background(), r.pool.breakers.NewRun())
	for i := 0; i < 5; i++ {
		_, _ = down.Generate(trip, "x")
	}
	if st := r.pool.breakers.LLM().Snapshot().State; st != providers.BreakerOpen {
		t.Fatalf("breaker %s, want open", st)
	}
	r.clk.Advance(30 * time.Second)

	ctx := context.Background()
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r.pool.runOne(ctx, ctx)
		}()
	}
	close(start)
	wg.Wait()

	if c := r.pool.RunCounters(); c.DegradedRuns != 0 {
		t.Fatalf("degraded runs = %d, want 0 (counters %+v)", c.DegradedRuns, c)
	}
	got := r.byStatus()
	if got[storage.JobCompleted] != 1 || got[storage.JobPending] != workers-1 {
		t.Fatalf("after the probe: %v, want one completed, the rest waiting", got)
	}
	if n := calls.Load(); n != llmCallsPerRun {
		t.Fatalf("LLM calls = %d, want one full run (%d)", n, llmCallsPerRun)
	}
	r.noRetrySpent()
	if st := r.pool.breakers.LLM().Snapshot().State; st != providers.BreakerClosed {
		t.Fatalf("breaker %s after a good probe, want closed", st)
	}

	r.clk.Advance(time.Second)
	r.drain()
	if got := r.byStatus(); got[storage.JobCompleted] != workers {
		t.Fatalf("after the probe closed the breaker: %v", got)
	}
	if c := r.pool.RunCounters(); c.DegradedRuns != 0 {
		t.Fatalf("degraded runs = %d, want 0", c.DegradedRuns)
	}
	if n := calls.Load(); n != workers*llmCallsPerRun {
		t.Fatalf("LLM calls = %d, want %d", n, workers*llmCallsPerRun)
	}
}

// TestProviderBreakerUnusedProbeReturned: a run that reserved the
// half-open probe and made no call gives it back when it ends, so the
// next run may probe.
func TestProviderBreakerUnusedProbeReturned(t *testing.T) {
	clk := newFakeClock()
	b := providers.NewBreakers(providers.BreakersOptions{Clock: clk})
	t.Cleanup(b.Close)
	trip := providers.WithRunGuard(context.Background(), b.NewRun())
	for i := 0; i < 5; i++ {
		_ = providers.GuardEmbed(trip, func(context.Context) error { return errors.New("down") })
	}
	clk.Advance(30 * time.Second)
	first := b.NewRun()
	if _, ok := first.Reserve(b.Embedder()); !ok {
		t.Fatal("first run could not reserve the probe")
	}
	second := b.NewRun()
	if until, ok := second.Reserve(b.Embedder()); ok || !until.After(clk.Now()) {
		t.Fatalf("second reserve = %v %v, want wait", until, ok)
	}
	first.Release()
	if _, ok := second.Reserve(b.Embedder()); !ok {
		t.Fatal("probe not returned by a run that made no call")
	}
}
