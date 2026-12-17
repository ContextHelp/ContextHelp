package service

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/ambient/dedup"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// Visibility thresholds: crossing one records an event and refuses
// nothing.
const (
	// RepeatHitsEvent is the content-dedup hit of one key, within its
	// window, that records repeat_detected.
	RepeatHitsEvent = 5
	// RefusalEventWindow is how long a refusal event for one scope and
	// rule suppresses the next.
	RefusalEventWindow = 10 * time.Minute
	// ReplaysEvent replays of one job within ReplayEventWindow record
	// replay_repeated.
	ReplaysEvent      = 3
	ReplayEventWindow = time.Hour
	// PrincipalSubmissionsEvent submissions of one principal within
	// PrincipalEventWindow record principal.rate_exceeded.
	PrincipalSubmissionsEvent = 300
	PrincipalEventWindow      = time.Hour
	// OriginCapturesEvent captures of one URL host from one profile
	// within OriginEventWindow record origin.rate_exceeded.
	OriginCapturesEvent = 100
	OriginEventWindow   = 10 * time.Minute
)

// eventKeys bounds how many keys each counter and suppression holds.
const eventKeys = 4096

// runtimeSource is the source runtime events carry.
const runtimeSource = "service.admission"

// runtimeEvents decides when what admission and the breakers observed
// becomes an event, and records it. Its counters live in memory: a
// restart starts them over.
type runtimeEvents struct {
	now func() time.Time

	refusals *dedup.Cache // scope|rule, once per RefusalEventWindow
	replays  *dedup.Cache // job, once per ReplayEventWindow
	rates    *dedup.Cache // principal, once per PrincipalEventWindow
	origins  *dedup.Cache // host, once per OriginEventWindow

	// window counts outcomes over the last hour, for job stats.
	window hourWindow

	mu          sync.Mutex
	repeatHits  *windowCounts // principal|key within DedupWindow
	replayTimes *rollingTimes
	submissions *rollingTimes
	captures    *rollingTimes
}

func newRuntimeEvents(now func() time.Time) *runtimeEvents {
	once := func(w time.Duration) *dedup.Cache {
		return dedup.NewCache(dedup.WithWindow(w), dedup.WithCapacity(eventKeys), dedup.WithClock(now), dedup.WithFixedWindow())
	}
	return &runtimeEvents{
		now:         now,
		refusals:    once(RefusalEventWindow),
		replays:     once(ReplayEventWindow),
		rates:       once(PrincipalEventWindow),
		origins:     once(OriginEventWindow),
		repeatHits:  newWindowCounts(DedupWindow),
		replayTimes: newRollingTimes(ReplayEventWindow, ReplaysEvent),
		submissions: newRollingTimes(PrincipalEventWindow, PrincipalSubmissionsEvent+1),
		captures:    newRollingTimes(OriginEventWindow, OriginCapturesEvent+1),
	}
}

// observed is the service's runtime events, on the admission clock.
func (s *Service) observed() *runtimeEvents {
	a := s.admit()
	a.eventsOnce.Do(func() { a.runtime = newRuntimeEvents(a.clock) })
	return a.runtime
}

// record writes a runtime event; a failed write is logged, never the
// caller's error.
func (s *Service) record(ctx context.Context, topic kitbus.Topic, payload any) {
	if err := events.Record(context.WithoutCancel(ctx), s.Outbox(), s.Bus, topic, runtimeSource, payload); err != nil {
		slog.Warn("runtime event not recorded", "topic", string(topic))
		slog.Debug("runtime event not recorded", "topic", string(topic), "err", err)
	}
}

// principalOf is the principal ID a payload names: a restricted
// principal's, "" for the owner, system callers and unresolved callers.
func principalOf(scope admission.Scope) string {
	if scope.Class == admission.ClassPrincipal {
		return scope.ID
	}
	return ""
}

// noteRefusal records rate_limited for the first refusal of scope by
// err's rule in RefusalEventWindow. The instance limit's 503 is
// recorded by its state change (noteOverload), not per refusal.
func (s *Service) noteRefusal(ctx context.Context, scope admission.Scope, err error) {
	var rl *admission.RateLimitedError
	if !errors.As(err, &rl) {
		return
	}
	ev := s.observed()
	switch rl.Scope {
	case admission.ScopePrincipalLookup:
		ev.window.add(&ev.window.lookupLimited, ev.now())
	case admission.ScopePrincipalPending:
		ev.window.add(&ev.window.pendingRefused, ev.now())
	default:
		ev.window.add(&ev.window.rateLimited, ev.now())
	}
	key := rl.Scope + "|" + scope.String()
	if rl.Scope == admission.ScopeInstance {
		key = rl.Scope
	}
	if s.observed().refusals.IsDuplicate(key) {
		return
	}
	p := events.RateLimitedPayload{SchemaVersion: events.RuntimeSchemaVersion, Scope: rl.Scope,
		Limit: rl.Limit, WindowS: int(rl.Window.Seconds()), RetryAfterS: admission.RetryAfterSeconds(rl.RetryAfter)}
	if rl.Scope != admission.ScopeInstance {
		p.Principal = principalOf(scope)
	}
	s.record(ctx, events.TopicCaptureRateLimited, p)
}

// noteOverload records the instance limit's state changes.
func (s *Service) noteOverload(ctx context.Context, changed, overloaded bool, pending int) {
	if !changed {
		return
	}
	topic := events.TopicQueueRecovered
	if overloaded {
		topic = events.TopicQueueOverloaded
	}
	s.record(ctx, topic, events.QueuePayload{SchemaVersion: events.RuntimeSchemaVersion, Pending: pending, MaxPending: MaxPending})
}

// noteDedupHit counts a content-dedup answer and records
// repeat_detected at the RepeatHitsEvent-th hit of one key in its
// window.
func (s *Service) noteDedupHit(ctx context.Context, principal, stored, jobID string) {
	ev := s.observed()
	ev.window.add(&ev.window.dedupHits, ev.now())
	ev.mu.Lock()
	n := ev.repeatHits.add(principal+"|"+stored, ev.now())
	ev.mu.Unlock()
	if n != RepeatHitsEvent {
		return
	}
	s.record(ctx, events.TopicCaptureRepeatDetected, events.RepeatDetectedPayload{
		SchemaVersion: events.RuntimeSchemaVersion, Principal: principal, JobID: jobID,
		Hits: n, WindowS: int(DedupWindow.Seconds())})
}

// noteReplay records replay_repeated when job id was replayed
// ReplaysEvent times within ReplayEventWindow, once per job per window.
func (s *Service) noteReplay(ctx context.Context, id string) {
	ev := s.observed()
	ev.window.add(&ev.window.replays, ev.now())
	ev.mu.Lock()
	n := ev.replayTimes.add(id, ev.now())
	ev.mu.Unlock()
	if n < ReplaysEvent || ev.replays.IsDuplicate(id) {
		return
	}
	count := n
	if job, err := s.store.Jobs().Get(ctx, id); err == nil && job != nil {
		count = job.ReplayCount
	}
	s.record(ctx, events.TopicJobReplayRepeated, events.ReplayRepeatedPayload{
		SchemaVersion: events.RuntimeSchemaVersion, JobID: id, ReplayCount: count,
		ReplaysInWindow: n, WindowS: int(ReplayEventWindow.Seconds())})
}

// noteSubmission counts admitted new work per scope key and records
// principal.rate_exceeded past PrincipalSubmissionsEvent within
// PrincipalEventWindow, once per scope key per window. It is visibility,
// not admission: the owner and system callers, whom the admission
// limits do not refuse, are counted too. The event names a restricted
// principal's ID; it is empty for the other scopes.
func (s *Service) noteSubmission(ctx context.Context, scope admission.Scope) {
	ev := s.observed()
	ev.window.add(&ev.window.submitted, ev.now())
	if scope.IsZero() {
		return
	}
	key := scope.String()
	ev.mu.Lock()
	n := ev.submissions.add(key, ev.now())
	ev.mu.Unlock()
	if n <= PrincipalSubmissionsEvent || ev.rates.IsDuplicate(key) {
		return
	}
	s.record(ctx, events.TopicPrincipalRateExceeded, events.PrincipalRatePayload{
		SchemaVersion: events.RuntimeSchemaVersion, Principal: principalOf(scope), Count: n,
		WindowS: int(PrincipalEventWindow.Seconds())})
}

// noteCapture counts a capture of rawURL's host from profile and
// records origin.rate_exceeded past OriginCapturesEvent within
// OriginEventWindow, once per host per window. The event names the
// host only.
func (s *Service) noteCapture(ctx context.Context, profile, rawURL string) {
	host := urlHost(rawURL)
	if host == "" {
		return
	}
	ev := s.observed()
	ev.mu.Lock()
	n := ev.captures.add(profile+"\x00"+host, ev.now())
	ev.mu.Unlock()
	if n <= OriginCapturesEvent || ev.origins.IsDuplicate(host) {
		return
	}
	s.record(ctx, events.TopicOriginRateExceeded, events.OriginRatePayload{
		SchemaVersion: events.RuntimeSchemaVersion, Host: host, Count: n,
		WindowS: int(OriginEventWindow.Seconds())})
}

// urlHost is rawURL's lowercased host, "" when it has none.
func urlHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// ProviderCircuitChanged records a provider breaker opening or closing.
// The worker's breakers call it (providers.BreakersOptions.OnChange).
func (s *Service) ProviderCircuitChanged(st providers.BreakerState) {
	p := events.CircuitPayload{SchemaVersion: events.RuntimeSchemaVersion, Provider: st.Name, Trips: st.Trips}
	topic := events.TopicProviderCircuitClosed
	if st.State == providers.BreakerOpen {
		topic = events.TopicProviderCircuitOpened
		until := st.OpenUntil.UTC()
		p.OpenUntil = &until
	}
	s.record(context.Background(), topic, p)
}

// windowCounts counts hits per key in a fixed window from the key's
// first hit.
type windowCounts struct {
	window time.Duration
	m      map[string]*windowCount
}

type windowCount struct {
	start time.Time
	n     int
}

func newWindowCounts(window time.Duration) *windowCounts {
	return &windowCounts{window: window, m: map[string]*windowCount{}}
}

// add counts a hit of key at now and returns its count in the window.
func (w *windowCounts) add(key string, now time.Time) int {
	c, ok := w.m[key]
	if !ok || now.Sub(c.start) >= w.window {
		if !ok && len(w.m) >= eventKeys {
			w.sweep(now)
			if len(w.m) >= eventKeys {
				return 0
			}
		}
		c = &windowCount{start: now}
		w.m[key] = c
	}
	c.n++
	return c.n
}

func (w *windowCounts) sweep(now time.Time) {
	for k, c := range w.m {
		if now.Sub(c.start) >= w.window {
			delete(w.m, k)
		}
	}
}

// rollingTimes counts events per key in a rolling window, keeping at
// most keep times per key (enough to tell a threshold is crossed).
type rollingTimes struct {
	window time.Duration
	keep   int
	m      map[string][]time.Time
}

func newRollingTimes(window time.Duration, keep int) *rollingTimes {
	return &rollingTimes{window: window, keep: keep, m: map[string][]time.Time{}}
}

// add records an event of key at now and returns how many of its kept
// events fall in the window ending now.
func (r *rollingTimes) add(key string, now time.Time) int {
	ts, ok := r.m[key]
	if !ok && len(r.m) >= eventKeys {
		r.sweep(now)
		if len(r.m) >= eventKeys {
			return 0
		}
	}
	ts = append(ts, now)
	cut := 0
	for cut < len(ts) && now.Sub(ts[cut]) >= r.window {
		cut++
	}
	ts = ts[cut:]
	if len(ts) > r.keep {
		ts = ts[len(ts)-r.keep:]
	}
	r.m[key] = ts
	return len(ts)
}

func (r *rollingTimes) sweep(now time.Time) {
	for k, ts := range r.m {
		if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= r.window {
			delete(r.m, k)
		}
	}
}
