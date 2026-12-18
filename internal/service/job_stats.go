package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrOwnerOnlyStats is job stats asked for by a caller other than the
// owner: they describe every tenant's activity (ADR-080 §6, jobs are
// owner-only). No partial answer is given.
var ErrOwnerOnlyStats = errors.New("job stats are owner-only")

// JobStats is what the job queue and admission did: counts from the
// store, and, when Live, the running server's in-memory counters.
type JobStats struct {
	// Live is true when the in-memory fields come from a running
	// server; false leaves them out.
	Live       bool          `json:"live"`
	Jobs       JobCounts     `json:"jobs"`
	Queue      QueueStats    `json:"queue"`
	Providers  []ProviderRun `json:"providers,omitempty"`
	Window1h   *WindowStats  `json:"window_1h,omitempty"`
	TopPrin1h  []PrinCount   `json:"top_principals_1h,omitempty"`
	TopHost10m []HostCount   `json:"top_hosts_10m,omitempty"`
	Thresholds Thresholds    `json:"thresholds"`
}

// QueueStats is the pending queue against its limit. The pointer
// fields are in-memory (nil when not Live).
type QueueStats struct {
	Pending    int   `json:"pending"`
	MaxPending int   `json:"max_pending"`
	Overloaded *bool `json:"overloaded,omitempty"`
	// RetriesWaiting counts pending jobs held back until a later time:
	// retries in their backoff and runs deferred by a provider breaker.
	RetriesWaiting  int    `json:"retries_waiting"`
	DeferredAtStart *int64 `json:"deferred_at_start,omitempty"`
	DegradedRuns    *int64 `json:"degraded_runs,omitempty"`
}

// ProviderRun is one provider breaker's state.
type ProviderRun struct {
	Name       string     `json:"name"`
	State      string     `json:"state"`
	OpenUntil  *time.Time `json:"open_until,omitempty"`
	Trips      uint64     `json:"trips"`
	LastTripAt *time.Time `json:"last_trip_at,omitempty"`
}

// WindowStats counts admission outcomes over the last hour.
type WindowStats struct {
	Submitted int64 `json:"submitted"`
	// DedupHits counts every request answered with an earlier capture
	// in the dedup window: exact duplicates and DedupUpdated, the
	// resubmits merged into it.
	DedupHits               int64 `json:"dedup_hits"`
	DedupUpdated            int64 `json:"dedup_updated"`
	LookupLimited           int64 `json:"lookup_limited"`
	RateLimited             int64 `json:"rate_limited"`
	PrincipalPendingRefused int64 `json:"principal_pending_refused"`
	Overloaded              int64 `json:"overloaded"`
	Replays                 int64 `json:"replays"`
	ReplaysDeferred         int64 `json:"replays_deferred"`
	DegradedRuns            int64 `json:"degraded_runs"`
	// AmendmentsDropped counts the resubmit amendments the worker did
	// not apply because the capture's result ended up sealed.
	AmendmentsDropped int64 `json:"amendments_dropped"`
}

// PrinCount is one restricted principal's submissions.
type PrinCount struct {
	Principal string `json:"principal"`
	Submitted int    `json:"submitted"`
}

// HostCount is one URL host's captures, over every profile.
type HostCount struct {
	Host     string `json:"host"`
	Captures int    `json:"captures"`
}

// Thresholds are the admission rules in force.
type Thresholds struct {
	DedupWindowS        int `json:"dedup_window_s"`
	LookupsPerMin       int `json:"lookups_per_min"`
	PrincipalPerMin     int `json:"principal_per_min"`
	InstancePerMin      int `json:"instance_per_min"`
	PrincipalMaxPending int `json:"principal_max_pending"`
	MaxPending          int `json:"max_pending"`
	RecoverPending      int `json:"recover_pending"`
	PendingRetryAfterS  int `json:"pending_retry_after_s"`
}

// topN is how many principals and hosts the top lists hold.
const topN = 5

// runtimeSources is what the running server lends job stats: its
// provider breakers and its worker pool's counts.
type runtimeSources struct {
	breakers *providers.Breakers
	counters func() jobs.RunCounters
}

// SetRuntimeSources marks this service as the running server's and
// gives job stats its provider breakers and worker counts. Without it
// JobStats is not Live.
func (s *Service) SetRuntimeSources(b *providers.Breakers, counters func() jobs.RunCounters) {
	s.sourcesMu.Lock()
	s.sources = &runtimeSources{breakers: b, counters: counters}
	s.sourcesMu.Unlock()
}

func (s *Service) runtimeSources() *runtimeSources {
	s.sourcesMu.Lock()
	defer s.sourcesMu.Unlock()
	return s.sources
}

// JobStats reports the job queue and admission to the owner; any other
// caller gets ErrOwnerOnlyStats.
func (s *Service) JobStats(ctx context.Context) (JobStats, error) {
	if v, ok := sharing.FromContext(ctx); ok && !v.IsUnrestricted() {
		return JobStats{}, ErrOwnerOnlyStats
	}
	now := s.admit().clock()
	out := JobStats{Thresholds: currentThresholds(), Queue: QueueStats{MaxPending: MaxPending}}
	jc, err := s.jobCounts(ctx)
	if err != nil {
		return JobStats{}, err
	}
	out.Jobs = jc
	pc, err := s.store.Jobs().PendingCounts(ctx, "", now)
	if err != nil {
		return JobStats{}, fmt.Errorf("job stats: %w", err)
	}
	out.Queue.Pending, out.Queue.RetriesWaiting = pc.Total, pc.Waiting

	src := s.runtimeSources()
	if src == nil {
		return out, nil
	}
	out.Live = true
	a := s.admit()
	a.mu.Lock()
	overloaded := a.overloaded
	a.mu.Unlock()
	out.Queue.Overloaded = &overloaded
	if src.counters != nil {
		rc := src.counters()
		out.Queue.DeferredAtStart, out.Queue.DegradedRuns = &rc.DeferredAtStart, &rc.DegradedRuns
	}
	if src.breakers != nil {
		for _, pb := range src.breakers.All() {
			st := pb.Snapshot()
			pr := ProviderRun{Name: st.Name, State: st.State, Trips: st.Trips}
			if !st.OpenUntil.IsZero() {
				u := st.OpenUntil.UTC()
				pr.OpenUntil = &u
			}
			if !st.LastTripAt.IsZero() {
				l := st.LastTripAt.UTC()
				pr.LastTripAt = &l
			}
			out.Providers = append(out.Providers, pr)
		}
	}
	w := s.observed().window.read(now)
	out.Window1h = &w
	out.TopPrin1h, out.TopHost10m = s.observed().tops(now)
	return out, nil
}

// jobCounts counts jobs by status in the store, and their replays.
func (s *Service) jobCounts(ctx context.Context) (JobCounts, error) {
	var jc JobCounts
	for _, c := range []struct {
		status storage.JobStatus
		into   *int
	}{
		{storage.JobPending, &jc.Pending},
		{storage.JobRunning, &jc.Running},
		{storage.JobCompleted, &jc.Completed},
		{storage.JobFailed, &jc.Failed},
	} {
		_, n, err := s.store.Jobs().List(ctx, storage.JobFilter{Status: c.status, Limit: 1})
		if err != nil {
			return JobCounts{}, fmt.Errorf("count %s jobs: %w", c.status, err)
		}
		*c.into = n
		jc.Total += n
	}
	replays, err := s.store.Jobs().ReplayTotal(ctx)
	if err != nil {
		return JobCounts{}, fmt.Errorf("count job replays: %w", err)
	}
	jc.Replays = replays
	return jc, nil
}

func currentThresholds() Thresholds {
	return Thresholds{
		DedupWindowS:        int(DedupWindow.Seconds()),
		LookupsPerMin:       LookupsPerMinute,
		PrincipalPerMin:     PerScopePerMinute,
		InstancePerMin:      InstancePerMinute,
		PrincipalMaxPending: PrincipalMaxPending,
		MaxPending:          MaxPending,
		RecoverPending:      RecoverPending,
		PendingRetryAfterS:  int(PendingRetryAfter.Seconds()),
	}
}

// RunDeferred and RunDegraded make the service the worker pool's run
// observer (jobs.WorkerPool.SetRunObserver): a degraded run counts in
// the hour's window.
func (s *Service) RunDeferred(*storage.Job) {}

// RunDegraded counts a run that completed without some LLM enrichment.
func (s *Service) RunDegraded(*storage.Job) {
	s.observed().window.add(&s.observed().window.degraded, s.admit().clock())
}

// AmendmentDropped counts a resubmit amendment the worker dropped
// because the capture's result ended up sealed.
func (s *Service) AmendmentDropped(*storage.Job) {
	s.observed().window.add(&s.observed().window.amendmentsDropped, s.admit().clock())
}

// noteDedupUpdated counts a resubmit merged into an earlier capture.
func (s *Service) noteDedupUpdated() {
	s.observed().window.add(&s.observed().window.dedupUpdated, s.admit().clock())
}

// tops are the hour's busiest restricted principals and the last ten
// minutes' busiest hosts.
func (ev *runtimeEvents) tops(now time.Time) ([]PrinCount, []HostCount) {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	var prins []PrinCount
	// The counter is keyed by scope key (V1 counts the owner too); the
	// list names restricted principals only, by ID.
	for key, ts := range ev.submissions.m {
		p, ok := strings.CutPrefix(key, string(admission.ClassPrincipal)+":")
		if !ok {
			continue
		}
		if n := inWindow(ts, now, ev.submissions.window); n > 0 {
			prins = append(prins, PrinCount{Principal: p, Submitted: n})
		}
	}
	sort.Slice(prins, func(i, j int) bool {
		if prins[i].Submitted != prins[j].Submitted {
			return prins[i].Submitted > prins[j].Submitted
		}
		return prins[i].Principal < prins[j].Principal
	})
	byHost := map[string]int{}
	for k, ts := range ev.captures.m {
		host := k[strings.IndexByte(k, 0)+1:]
		byHost[host] += inWindow(ts, now, ev.captures.window)
	}
	var hosts []HostCount
	for h, n := range byHost {
		if n > 0 {
			hosts = append(hosts, HostCount{Host: h, Captures: n})
		}
	}
	sort.Slice(hosts, func(i, j int) bool {
		if hosts[i].Captures != hosts[j].Captures {
			return hosts[i].Captures > hosts[j].Captures
		}
		return hosts[i].Host < hosts[j].Host
	})
	return prins[:min(len(prins), topN)], hosts[:min(len(hosts), topN)]
}

func inWindow(ts []time.Time, now time.Time, window time.Duration) int {
	n := 0
	for _, t := range ts {
		if now.Sub(t) < window {
			n++
		}
	}
	return n
}

// hourWindow counts admission outcomes per minute over the last hour.
type hourWindow struct {
	mu                                                               sync.Mutex
	submitted, dedupHits, lookupLimited, rateLimited, pendingRefused minuteRing
	overloaded, replays, replaysDeferred, degraded                   minuteRing
	dedupUpdated, amendmentsDropped                                  minuteRing
}

// minuteRing is 60 one-minute buckets.
type minuteRing struct {
	minute [60]int64 // the minute each bucket counts (Unix minutes)
	n      [60]int64
}

func (r *minuteRing) add(now time.Time) {
	m := now.Unix() / 60
	i := m % 60
	if r.minute[i] != m {
		r.minute[i], r.n[i] = m, 0
	}
	r.n[i]++
}

func (r *minuteRing) sum(now time.Time) int64 {
	m := now.Unix() / 60
	var total int64
	for i := range r.n {
		if m-r.minute[i] < 60 {
			total += r.n[i]
		}
	}
	return total
}

func (w *hourWindow) add(r *minuteRing, now time.Time) {
	w.mu.Lock()
	r.add(now)
	w.mu.Unlock()
}

func (w *hourWindow) read(now time.Time) WindowStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	return WindowStats{
		Submitted:               w.submitted.sum(now),
		DedupHits:               w.dedupHits.sum(now),
		LookupLimited:           w.lookupLimited.sum(now),
		RateLimited:             w.rateLimited.sum(now),
		PrincipalPendingRefused: w.pendingRefused.sum(now),
		Overloaded:              w.overloaded.sum(now),
		Replays:                 w.replays.sum(now),
		ReplaysDeferred:         w.replaysDeferred.sum(now),
		DegradedRuns:            w.degraded.sum(now),
		DedupUpdated:            w.dedupUpdated.sum(now),
		AmendmentsDropped:       w.amendmentsDropped.sum(now),
	}
}

// ReplayProviderWait caps the Retry-After of a replay refused for its
// providers: the breaker's cooldown left, at most this.
const ReplayProviderWait = 30 * time.Second

// providersReadyFor refuses the replay of failed job id while a provider
// its pipeline needs is unavailable in the running server (its breaker
// open, or half-open with the probe out): *admission.
// ProviderUnavailableError with the cooldown left, at most
// ReplayProviderWait, and the job stays failed. Outside a running server
// nothing is refused. A job that is gone is not refused here (the re-run
// answers it); a failed lookup is returned.
func (s *Service) providersReadyFor(ctx context.Context, id string) error {
	src := s.runtimeSources()
	if src == nil || src.breakers == nil {
		return nil
	}
	job, err := s.store.Jobs().Get(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("replay provider check: %w", err)
	}
	if job == nil {
		return nil
	}
	provider, until, unavailable := jobs.UnavailableProvider(ctx, s.Pipes, src.breakers, job.Pipeline)
	if !unavailable {
		return nil
	}
	now := s.admit().clock()
	ev := s.observed()
	ev.window.add(&ev.window.replaysDeferred, now)
	wait := min(max(until.Sub(now), time.Second), ReplayProviderWait)
	return &admission.ProviderUnavailableError{Provider: provider, OpenUntil: until.UTC(), RetryAfter: wait}
}
