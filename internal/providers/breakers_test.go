package providers

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	llmerrors "hop.top/kit/go/ai/llm/errors"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }
func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// downLLM fails every call while down and counts the calls that
// reached it (left the process).
type downLLM struct {
	mu    sync.Mutex
	down  bool
	calls int
	err   error
}

func (c *downLLM) Name() string { return "counting" }
func (c *downLLM) Generate(_ context.Context, _ string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	if c.down {
		if c.err != nil {
			return "", c.err
		}
		return "", errors.New("dial tcp: connection refused")
	}
	return "ok", nil
}

func newTestBreakers(t *testing.T) (*Breakers, *testClock) {
	t.Helper()
	clk := &testClock{t: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	b := NewBreakers(BreakersOptions{Clock: clk})
	t.Cleanup(b.Close)
	return b, clk
}

// TestBreakerOpensAfterFiveAndRefusesWithoutCalling: five consecutive
// transport failures open the LLM breaker for 30 s; further calls under
// a run guard are refused without leaving the process, and the guard
// counts every failed or refused call.
func TestBreakerOpensAfterFiveAndRefusesWithoutCalling(t *testing.T) {
	b, clk := newTestBreakers(t)
	llm := &downLLM{down: true}
	p := Recorded(llm)
	g := b.NewRun()
	ctx := WithRunGuard(context.Background(), g)
	for i := 0; i < 8; i++ {
		if _, err := p.Generate(ctx, "x"); err == nil {
			t.Fatalf("call %d succeeded", i)
		}
	}
	if llm.calls != 5 {
		t.Fatalf("calls that left the process = %d, want 5", llm.calls)
	}
	if g.LLMTrouble() != 8 {
		t.Fatalf("LLMTrouble = %d, want 8", g.LLMTrouble())
	}
	if !g.Paid() {
		t.Fatal("run not marked paid after calls left the process")
	}
	s := b.LLM().Snapshot()
	if s.State != BreakerOpen || !s.OpenUntil.Equal(clk.Now().Add(30*time.Second)) || s.Trips != 1 {
		t.Fatalf("snapshot = %+v", s)
	}
	if until, ok := b.LLM().Ready(); ok || !until.Equal(s.OpenUntil) {
		t.Fatalf("Ready = %v %v, want wait until %v", until, ok, s.OpenUntil)
	}
	// Half-open after the cooldown: one probe; it succeeds and closes.
	clk.Advance(30 * time.Second)
	if _, ok := b.LLM().Ready(); !ok {
		t.Fatal("not ready once half-open")
	}
	llm.down = false
	if _, err := p.Generate(WithRunGuard(context.Background(), b.NewRun()), "x"); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if b.LLM().Snapshot().State != BreakerClosed {
		t.Fatalf("state after a good probe = %s", b.LLM().Snapshot().State)
	}
}

// TestBreakerIgnoresCallsOutsideARun: without a run guard (CLI, query
// paths) nothing is refused or counted.
func TestBreakerIgnoresCallsOutsideARun(t *testing.T) {
	b, _ := newTestBreakers(t)
	llm := &downLLM{down: true}
	p := Recorded(llm)
	for i := 0; i < 10; i++ {
		_, _ = p.Generate(context.Background(), "x")
	}
	if llm.calls != 10 || b.LLM().Snapshot().State != BreakerClosed {
		t.Fatalf("calls %d state %s", llm.calls, b.LLM().Snapshot().State)
	}
}

// TestBreakerPerInputFailuresDoNotTrip: answers that are about the
// object (a 400, an unusable reply) do not feed the breaker; 5xx and 429
// do, and so do a refused key (401, 403) and a model the provider does
// not have (404): every call fails until the operator acts.
func TestBreakerPerInputFailuresDoNotTrip(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		trip bool
	}{
		{"http 400", llmerrors.NewHTTPStatusError(400, "bad request"), false},
		{"http 422", llmerrors.NewHTTPStatusError(422, "unprocessable"), false},
		{"http 401", llmerrors.NewHTTPStatusError(401, "unauthorized"), true},
		{"http 403", llmerrors.NewHTTPStatusError(403, "forbidden"), true},
		{"http 404 model", llmerrors.NewHTTPStatusError(404, "no such model"), true},
		{"auth", llmerrors.NewAuth("anthropic", errors.New("invalid x-api-key")), true},
		{"permission denied", llmerrors.NewPermissionDenied("anthropic", errors.New("no access")), true},
		{"model not found", llmerrors.NewModel("gone-model", "openai"), true},
		{"http 500", llmerrors.NewHTTPStatusError(500, "boom"), true},
		{"http 429", llmerrors.NewHTTPStatusError(429, "slow down"), true},
		{"timeout", &CallTimeoutError{Role: "llm", Err: context.DeadlineExceeded}, true},
		{"transport", errors.New("connection reset by peer"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _ := newTestBreakers(t)
			llm := &downLLM{down: true, err: tc.err}
			p := Recorded(llm)
			ctx := WithRunGuard(context.Background(), b.NewRun())
			for i := 0; i < 6; i++ {
				_, _ = p.Generate(ctx, "x")
			}
			if got := b.LLM().Snapshot().State == BreakerOpen; got != tc.trip {
				t.Fatalf("open = %v, want %v", got, tc.trip)
			}
		})
	}
}

// TestBreakerEmbedderRefusalIsAnError: an open embedder breaker refuses
// the call with ErrProviderUnavailable, which the run sees as an error.
func TestBreakerEmbedderRefusalIsAnError(t *testing.T) {
	b, _ := newTestBreakers(t)
	g := b.NewRun()
	ctx := WithRunGuard(context.Background(), g)
	calls := 0
	failing := func(context.Context) error { calls++; return errors.New("connection refused") }
	for i := 0; i < 5; i++ {
		if err := GuardEmbed(ctx, failing); err == nil {
			t.Fatal("failure swallowed")
		}
	}
	err := GuardEmbed(ctx, failing)
	if !errors.Is(err, ErrProviderUnavailable) || calls != 5 {
		t.Fatalf("refusal = %v, calls %d", err, calls)
	}
	if !g.EmbedderFailed() {
		t.Fatal("guard did not record the embedder failure")
	}
}

// TestBreakerHalfOpenProbeTakenWaits: while one run holds the half-open
// probe, another run asking Ready is told to wait.
func TestBreakerHalfOpenProbeTakenWaits(t *testing.T) {
	b, clk := newTestBreakers(t)
	for i := 0; i < 5; i++ {
		_ = GuardEmbed(WithRunGuard(context.Background(), b.NewRun()), func(context.Context) error { return errors.New("down") })
	}
	clk.Advance(30 * time.Second)
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		_ = GuardEmbed(WithRunGuard(context.Background(), b.NewRun()), func(context.Context) error {
			close(started)
			<-release
			return nil
		})
		close(done)
	}()
	<-started
	if until, ok := b.Embedder().Ready(); ok || !until.After(clk.Now()) {
		t.Fatalf("Ready while the probe is out = %v %v", until, ok)
	}
	close(release)
	<-done
	if _, ok := b.Embedder().Ready(); !ok {
		t.Fatal("not ready after the probe closed the breaker")
	}
}

// TestBreakerProbeReservationExpires: a run that keeps the half-open
// probe and has not called the provider one cooldown later loses it:
// the next run may take the probe, the first run's late call is refused
// without leaving the process, and its Release leaves the new holder's
// reservation alone.
func TestBreakerProbeReservationExpires(t *testing.T) {
	b, clk := newTestBreakers(t)
	for i := 0; i < 5; i++ {
		_ = GuardEmbed(WithRunGuard(context.Background(), b.NewRun()), func(context.Context) error { return errors.New("down") })
	}
	clk.Advance(providerCooldown)
	pb := b.Embedder()
	slow, next := b.NewRun(), b.NewRun()
	if _, ok := slow.Reserve(pb); !ok {
		t.Fatal("first run could not reserve the probe")
	}

	clk.Advance(providerCooldown - time.Second)
	if _, ok := next.Reserve(pb); ok {
		t.Fatal("probe taken while still reserved")
	}
	if _, ok := pb.Ready(); ok {
		t.Fatal("Ready while the probe is reserved")
	}

	clk.Advance(time.Second)
	if _, ok := pb.Ready(); !ok {
		t.Fatal("not ready once the reservation expired")
	}
	if _, ok := next.Reserve(pb); !ok {
		t.Fatal("next run could not take the expired reservation")
	}
	slow.Release()
	if _, ok := b.NewRun().Reserve(pb); ok {
		t.Fatal("expired holder's Release dropped the new reservation")
	}

	calls := 0
	err := GuardEmbed(WithRunGuard(context.Background(), slow), func(context.Context) error { calls++; return nil })
	if !errors.Is(err, ErrProviderUnavailable) || calls != 0 {
		t.Fatalf("late call of the expired holder = %v (calls %d), want refused without calling", err, calls)
	}
	if err := GuardEmbed(WithRunGuard(context.Background(), next), func(context.Context) error { calls++; return nil }); err != nil || calls != 1 {
		t.Fatalf("new holder's probe = %v (calls %d), want it to run", err, calls)
	}
	if st := pb.Snapshot().State; st != BreakerClosed {
		t.Fatalf("breaker %s after a good probe, want closed", st)
	}
}

// An expired reservation nobody took is still the holder's to use.
func TestBreakerExpiredReservationStillServesItsRun(t *testing.T) {
	b, clk := newTestBreakers(t)
	for i := 0; i < 5; i++ {
		_ = GuardEmbed(WithRunGuard(context.Background(), b.NewRun()), func(context.Context) error { return errors.New("down") })
	}
	clk.Advance(providerCooldown)
	slow := b.NewRun()
	if _, ok := slow.Reserve(b.Embedder()); !ok {
		t.Fatal("could not reserve the probe")
	}
	clk.Advance(2 * probeReservationTTL)
	if err := GuardEmbed(WithRunGuard(context.Background(), slow), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("probe of the expired holder = %v, want it to run", err)
	}
}

// Once the reservation expired, a run already under way (it started
// before the breaker half-opened, so it reserved nothing) may probe.
func TestBreakerExpiredReservationLetsAnotherRunProbe(t *testing.T) {
	b, clk := newTestBreakers(t)
	for i := 0; i < 5; i++ {
		_ = GuardEmbed(WithRunGuard(context.Background(), b.NewRun()), func(context.Context) error { return errors.New("down") })
	}
	clk.Advance(providerCooldown)
	running := b.NewRun()
	if _, ok := b.NewRun().Reserve(b.Embedder()); !ok {
		t.Fatal("could not reserve the probe")
	}
	if err := GuardEmbed(WithRunGuard(context.Background(), running), func(context.Context) error { return nil }); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("call while the probe is reserved for another run = %v, want refused", err)
	}
	clk.Advance(probeReservationTTL)
	if err := GuardEmbed(WithRunGuard(context.Background(), running), func(context.Context) error { return nil }); err != nil {
		t.Fatalf("call after the reservation expired = %v, want it to probe", err)
	}
}

// TestBreakerHonoursProviderRetryAfter: a provider that asks to wait
// (429 with Retry-After) keeps its breaker open at least that long,
// capped at MaxProviderRetryAfter; a shorter wait leaves the cooldown.
// The run guard reports the wait, for the job's retry time.
func TestBreakerHonoursProviderRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name       string
		retryAfter time.Duration
		openFor    time.Duration
	}{
		{"longer than the cooldown", 2 * time.Minute, 2 * time.Minute},
		{"capped", time.Hour, MaxProviderRetryAfter},
		{"shorter than the cooldown", 5 * time.Second, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, clk := newTestBreakers(t)
			t0 := clk.Now()
			llm := &downLLM{down: true, err: llmerrors.NewRateLimit("openai", tc.retryAfter)}
			p := Recorded(llm)
			g := b.NewRun()
			ctx := WithRunGuard(context.Background(), g)
			for i := 0; i < 5; i++ {
				_, _ = p.Generate(ctx, "x")
			}
			if want := t0.Add(min(tc.retryAfter, MaxProviderRetryAfter)); !g.RetryNotBefore().Equal(want) {
				t.Fatalf("run retry not before = %v, want %v", g.RetryNotBefore(), want)
			}
			s := b.LLM().Snapshot()
			if s.State != BreakerOpen || !s.OpenUntil.Equal(t0.Add(tc.openFor)) {
				t.Fatalf("snapshot = %+v, want open until %v", s, t0.Add(tc.openFor))
			}
			if until, ok := b.LLM().Ready(); ok || !until.Equal(t0.Add(tc.openFor)) {
				t.Fatalf("Ready = %v %v, want wait until %v", until, ok, t0.Add(tc.openFor))
			}

			// Past the cooldown, still inside the provider's wait: refused
			// without a call.
			if tc.openFor > 30*time.Second {
				clk.Advance(30 * time.Second)
				if st := b.LLM().Snapshot().State; st != BreakerOpen {
					t.Fatalf("state after the cooldown, inside the wait = %s, want open", st)
				}
				before := llm.calls
				_, _ = p.Generate(WithRunGuard(context.Background(), b.NewRun()), "x")
				if llm.calls != before {
					t.Fatal("a call left the process inside the provider's wait")
				}
			}

			// At the end of the wait one probe goes out and closes it.
			clk.Set(t0.Add(tc.openFor))
			llm.mu.Lock()
			llm.down = false
			llm.mu.Unlock()
			if _, err := p.Generate(WithRunGuard(context.Background(), b.NewRun()), "x"); err != nil {
				t.Fatalf("probe at the end of the wait: %v", err)
			}
			if st := b.LLM().Snapshot().State; st != BreakerClosed {
				t.Fatalf("state after a good probe = %s", st)
			}
		})
	}
}
