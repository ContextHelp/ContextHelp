package providers

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	llmerrors "hop.top/kit/go/ai/llm/errors"
	"hop.top/kit/go/core/breaker"
)

// Provider breaker names: one breaker per paid provider the job worker
// calls.
const (
	BreakerLLM      = "provider.llm"
	BreakerEmbedder = "provider.embedder"
)

// Breaker states as Snapshot reports them.
const (
	BreakerClosed   = "closed"
	BreakerOpen     = "open"
	BreakerHalfOpen = "half_open"
)

// ErrProviderUnavailable is what a guarded call returns, without calling
// the provider, while the provider's breaker is open.
var ErrProviderUnavailable = errors.New("provider unavailable: circuit open")

// BreakerState is a point-in-time view of one provider breaker.
type BreakerState struct {
	Name  string
	State string
	// OpenUntil is when an open breaker lets its probe through; zero
	// unless State is open.
	OpenUntil  time.Time
	Trips      uint64
	LastTripAt time.Time
}

// BreakersOptions configures NewBreakers. Zero values keep kit's
// breaker-v1 defaults: 5 consecutive failures open a breaker for 30 s,
// then one probe.
type BreakersOptions struct {
	Clock breaker.Clock
	// OnChange is called after a breaker opens or closes.
	OnChange func(BreakerState)
}

// Breakers holds the job worker's provider breakers, one for the LLM and
// one for the embedder. Only calls made under a RunGuard (a job run)
// consult them.
type Breakers struct {
	llm, embedder *ProviderBreaker
}

// NewBreakers builds the provider breakers.
func NewBreakers(o BreakersOptions) *Breakers {
	clk := o.Clock
	if clk == nil {
		clk = wallClock{}
	}
	return &Breakers{
		llm:      newProviderBreaker(BreakerLLM, clk, o.OnChange),
		embedder: newProviderBreaker(BreakerEmbedder, clk, o.OnChange),
	}
}

// LLM is the LLM provider's breaker.
func (b *Breakers) LLM() *ProviderBreaker { return b.llm }

// Embedder is the embedding provider's breaker.
func (b *Breakers) Embedder() *ProviderBreaker { return b.embedder }

// All is every breaker, LLM first.
func (b *Breakers) All() []*ProviderBreaker { return []*ProviderBreaker{b.llm, b.embedder} }

// Close drops the breakers from kit's process registry.
func (b *Breakers) Close() {
	for _, pb := range b.All() {
		pb.close()
	}
}

type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// registryMu serialises registering breakers in kit's process-wide
// registry, which refuses a second breaker under one name. Several
// servers in one process (tests) each hold their own breaker objects;
// the registry keeps the newest.
var registryMu sync.Mutex

// ProviderBreaker is a kit breaker over one provider plus what kit does
// not expose: when an open breaker lets its probe through, and whether
// that probe is out.
type ProviderBreaker struct {
	name     string
	b        breaker.Breaker
	clock    breaker.Clock
	cooldown time.Duration
	onChange func(BreakerState)

	mu       sync.Mutex
	openedAt time.Time
	probing  bool
	// reserved is the run the half-open probe is kept for, from its
	// start check (reservedAt) until its first call or its end; nil when
	// none. Past probeReservationTTL it no longer holds other runs back.
	reserved   *RunGuard
	reservedAt time.Time
	// waitUntil is the latest time the provider asked callers to wait
	// for (its Retry-After, capped): the breaker, once open, stays open
	// at least until then.
	waitUntil time.Time
	trips     uint64
	lastTrip  time.Time
}

// providerCooldown is kit's default circuit delay, which the breakers
// keep (breaker-v1: 5 / 1 / 30 s).
const providerCooldown = 30 * time.Second

// probeReservationTTL bounds how long a run keeps the half-open probe
// without calling the provider: one providerCooldown. Runs that need the
// provider already waited that long for the probe; a run slow to call
// (or that never does) holds them back at most as long again, then the
// next run to start may take the probe.
const probeReservationTTL = providerCooldown

// MaxProviderRetryAfter caps how long a provider's Retry-After holds its
// breaker open and the job's retry back: a provider asking for an hour
// is tried again after this.
const MaxProviderRetryAfter = 10 * time.Minute

// providerRetryAfter is the wait a provider's error asks for (kit's
// rate-limit error with Retry-After), capped at MaxProviderRetryAfter;
// zero when it asks for none.
func providerRetryAfter(err error) time.Duration {
	var rl *llmerrors.ErrRateLimit
	if !errors.As(err, &rl) || rl.RetryAfter <= 0 {
		return 0
	}
	return min(rl.RetryAfter, MaxProviderRetryAfter)
}

func newProviderBreaker(name string, clk breaker.Clock, onChange func(BreakerState)) *ProviderBreaker {
	registryMu.Lock()
	defer registryMu.Unlock()
	breaker.Unregister(name)
	return &ProviderBreaker{
		name:     name,
		b:        breaker.New(name, breaker.WithCircuit(breaker.CircuitOpts{}), breaker.WithClock(clk)),
		clock:    clk,
		cooldown: providerCooldown,
		onChange: onChange,
	}
}

func (pb *ProviderBreaker) close() {
	registryMu.Lock()
	defer registryMu.Unlock()
	if cur, ok := breaker.Lookup(pb.name); ok && cur == pb.b {
		breaker.Unregister(pb.name)
	}
}

// Name is the breaker's name (BreakerLLM, BreakerEmbedder).
func (pb *ProviderBreaker) Name() string { return pb.name }

func stateName(s breaker.State) string {
	switch s {
	case breaker.Open:
		return BreakerOpen
	case breaker.HalfOpen:
		return BreakerHalfOpen
	default:
		return BreakerClosed
	}
}

// Snapshot is the breaker's state now.
func (pb *ProviderBreaker) Snapshot() BreakerState {
	st := pb.b.State()
	pb.mu.Lock()
	defer pb.mu.Unlock()
	out := BreakerState{Name: pb.name, State: stateName(st), Trips: pb.trips, LastTripAt: pb.lastTrip}
	if until, held := pb.openUntilLocked(st); held {
		out.State, out.OpenUntil = BreakerOpen, until
	}
	return out
}

// Ready reports whether a job that needs this provider may start now.
// It may not while the breaker is open (until is when it half-opens) or
// half-open with its one probe already out or kept for a run, for at
// most probeReservationTTL (until is a second from now: the probe
// settles it).
func (pb *ProviderBreaker) Ready() (until time.Time, ok bool) {
	st := pb.b.State()
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.readyLocked(st)
}

// openUntilLocked reports whether the breaker refuses every call now:
// open within its cooldown, or open or half-open while the provider's
// Retry-After lasts. until is the later of the two ends.
func (pb *ProviderBreaker) openUntilLocked(st breaker.State) (until time.Time, held bool) {
	if st == breaker.Closed {
		return time.Time{}, false
	}
	wait := pb.waitUntil.After(pb.clock.Now())
	if st == breaker.HalfOpen && !wait {
		return time.Time{}, false
	}
	until = pb.openedAt.Add(pb.cooldown)
	if pb.waitUntil.After(until) {
		until = pb.waitUntil
	}
	return until, true
}

// heldForLocked is the run the probe is kept for now: nil when none, or
// when the reservation is older than probeReservationTTL.
func (pb *ProviderBreaker) heldForLocked() *RunGuard {
	if pb.reserved == nil || !pb.clock.Now().Before(pb.reservedAt.Add(probeReservationTTL)) {
		return nil
	}
	return pb.reserved
}

func (pb *ProviderBreaker) readyLocked(st breaker.State) (time.Time, bool) {
	if until, held := pb.openUntilLocked(st); held {
		return until, false
	}
	if st == breaker.HalfOpen && (pb.probing || pb.heldForLocked() != nil) {
		return pb.clock.Now().Add(time.Second), false
	}
	return time.Time{}, true
}

// reserve is Ready for a run about to start under g: when the breaker
// is half-open and its probe free, the probe is kept for g, so runs
// starting alongside wait for it instead of starting and having their
// calls refused, for at most probeReservationTTL. A breaker g already
// holds is ready for g.
func (pb *ProviderBreaker) reserve(g *RunGuard) (until time.Time, ok bool) {
	st := pb.b.State()
	pb.mu.Lock()
	defer pb.mu.Unlock()
	if st == breaker.HalfOpen && pb.reserved == g {
		return time.Time{}, true
	}
	if until, ok := pb.readyLocked(st); !ok {
		return until, false
	}
	if st == breaker.HalfOpen {
		pb.reserved, pb.reservedAt = g, pb.clock.Now()
	}
	return time.Time{}, true
}

// unreserve gives back the probe kept for g, if it still is.
func (pb *ProviderBreaker) unreserve(g *RunGuard) {
	pb.mu.Lock()
	if pb.reserved == g {
		pb.reserved = nil
	}
	pb.mu.Unlock()
}

// allow takes a call permit for a call under g (nil outside a run):
// false while open, or half-open with the probe out or kept for
// another run.
func (pb *ProviderBreaker) allow(g *RunGuard) bool {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	before := pb.b.State()
	if held := pb.heldForLocked(); before == breaker.HalfOpen && held != nil && held != g {
		return false
	}
	if _, held := pb.openUntilLocked(before); held {
		return false
	}
	if pb.b.Allow() != nil {
		return false
	}
	if pb.reserved == g {
		pb.reserved = nil
	}
	if before == breaker.HalfOpen {
		pb.probing = true
	}
	return true
}

// askedToWait records that the provider asked callers to wait d: the
// breaker, once open, stays open at least until then.
func (pb *ProviderBreaker) askedToWait(d time.Duration) time.Time {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	until := pb.clock.Now().Add(d)
	if until.After(pb.waitUntil) {
		pb.waitUntil = until
	}
	return until
}

// record feeds one call outcome to the breaker and reports a transition.
func (pb *ProviderBreaker) record(success bool) {
	before := pb.b.State()
	pb.b.Record(success, 0)
	after := pb.b.State()
	pb.mu.Lock()
	pb.probing = false
	changed := before != after && (after == breaker.Open || after == breaker.Closed)
	if after == breaker.Open && before != breaker.Open {
		pb.openedAt = pb.clock.Now()
		pb.trips++
		pb.lastTrip = pb.openedAt
	}
	pb.mu.Unlock()
	if changed && pb.onChange != nil {
		pb.onChange(pb.Snapshot())
	}
}

// outcome classifies a provider call's error for the breaker: feed is
// false when the error says nothing about the provider's availability
// (the caller gave up); success is true when the provider answered
// about the object (a 4xx other than those below, an unusable reply).
// Transport errors, timeouts, 5xx, 408 and 429 are failures, and so are
// the answers that fail every call until the operator acts: a refused
// key (401, 403) and a model the provider does not have (404, or kit's
// model error). An expired key then opens the breaker, and the runs
// meanwhile are degraded and noted, not completed as if enriched.
func outcome(err error) (feed, success bool) {
	if err == nil {
		return true, true
	}
	if errors.Is(err, context.Canceled) {
		return false, false
	}
	var unusable *UnusableReplyError
	if errors.As(err, &unusable) || errors.Is(err, ErrSkippedAfterUnusableReply) {
		return true, true
	}
	var status *llmerrors.HTTPStatusError
	if errors.As(err, &status) {
		c := status.StatusCode
		if c >= 400 && c < 500 && !providerTrouble(c) {
			return true, true
		}
		return true, false
	}
	return true, false
}

// providerTrouble reports whether a 4xx says the provider cannot serve
// any call: a timeout or rate limit, a refused key, a missing model.
func providerTrouble(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooManyRequests,
		http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return false
}

// RunGuard is one job run's view of the provider breakers. The worker
// puts it on the run's context (WithRunGuard); a guarded call asks the
// provider's breaker first, is refused without leaving the process while
// it is open, and records its outcome. The guard counts what the worker
// needs to settle the run: whether any paid call left the process, how
// many LLM calls failed or were refused, and whether an embedder call
// failed or was refused.
type RunGuard struct {
	breakers   *Breakers
	paid       atomic.Bool
	llmTrouble atomic.Int64
	embedFail  atomic.Bool

	mu        sync.Mutex
	reserved  []*ProviderBreaker
	notBefore time.Time
}

// NewRun starts a run guard over b.
func (b *Breakers) NewRun() *RunGuard { return &RunGuard{breakers: b} }

type runGuardKey struct{}

// WithRunGuard carries g on ctx for the provider calls of one run.
func WithRunGuard(ctx context.Context, g *RunGuard) context.Context {
	if g == nil {
		return ctx
	}
	return context.WithValue(ctx, runGuardKey{}, g)
}

// RunGuardFrom is the run guard on ctx, nil outside a job run.
func RunGuardFrom(ctx context.Context) *RunGuard {
	g, _ := ctx.Value(runGuardKey{}).(*RunGuard)
	return g
}

// Reserve is pb's Ready for this run, before it starts: when pb is
// half-open with its probe free, the probe is kept for this run (its
// first call to the provider is the probe) and other runs wait for it.
// Release gives back a probe the run did not use.
func (g *RunGuard) Reserve(pb *ProviderBreaker) (until time.Time, ok bool) {
	until, ok = pb.reserve(g)
	if ok {
		g.mu.Lock()
		g.reserved = append(g.reserved, pb)
		g.mu.Unlock()
	}
	return until, ok
}

// Release gives back every probe kept for this run and not used: the
// run was put off, or ended without calling the provider.
func (g *RunGuard) Release() {
	g.mu.Lock()
	held := g.reserved
	g.reserved = nil
	g.mu.Unlock()
	for _, pb := range held {
		pb.unreserve(g)
	}
}

// RetryNotBefore is the latest time a provider called in this run asked
// to be left alone until (its Retry-After, capped at
// MaxProviderRetryAfter); zero when none asked. A retry of the run waits
// at least until then.
func (g *RunGuard) RetryNotBefore() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.notBefore
}

func (g *RunGuard) waitUntil(t time.Time) {
	g.mu.Lock()
	if t.After(g.notBefore) {
		g.notBefore = t
	}
	g.mu.Unlock()
}

// Paid reports whether any guarded call left the process in this run.
func (g *RunGuard) Paid() bool { return g.paid.Load() }

// LLMTrouble is the number of LLM calls in this run that failed for the
// provider's availability or were refused by its open breaker.
func (g *RunGuard) LLMTrouble() int { return int(g.llmTrouble.Load()) }

// EmbedderFailed reports whether an embedder call in this run failed for
// the provider's availability or was refused.
func (g *RunGuard) EmbedderFailed() bool { return g.embedFail.Load() }

// guard runs one call to the provider behind pb under g. trouble is
// called for a refused call and for a failure that feeds the breaker as
// one.
func (g *RunGuard) guard(pb *ProviderBreaker, trouble func(), call func() error) error {
	if !pb.allow(g) {
		trouble()
		return ErrProviderUnavailable
	}
	err := call()
	g.paid.Store(true)
	if d := providerRetryAfter(err); d > 0 {
		g.waitUntil(pb.askedToWait(d))
	}
	feed, success := outcome(err)
	if !feed && pb.b.State() == breaker.HalfOpen {
		// A probe the caller abandoned must still settle the breaker.
		feed, success = true, false
	}
	if feed {
		pb.record(success)
	}
	if feed && !success {
		trouble()
	}
	return err
}

// guardLLM runs an LLM call under the run guard on ctx, if any.
func guardLLM(ctx context.Context, call func() error) error {
	g := RunGuardFrom(ctx)
	if g == nil {
		return call()
	}
	return g.guard(g.breakers.llm, func() { g.llmTrouble.Add(1) }, call)
}

// GuardEmbed runs an embedding call under the run guard on ctx, if any.
// While the embedder's breaker is open the call is refused with
// ErrProviderUnavailable without running.
func GuardEmbed(ctx context.Context, call func(context.Context) error) error {
	g := RunGuardFrom(ctx)
	if g == nil {
		return call(ctx)
	}
	return g.guard(g.breakers.embedder, func() { g.embedFail.Store(true) }, func() error { return call(ctx) })
}

// Recorded wraps p as the provider factory wraps every LLM it builds:
// failed calls go to the context's call recorder and, inside a job run,
// through the LLM breaker.
func Recorded(p LLMProvider) LLMProvider { return recordLLM(p) }
