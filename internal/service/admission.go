package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Admission is the one component every path that creates or re-runs a
// job goes through, so the rules cannot differ by route. Each entry
// takes a ticket from admitLookup first, before any hash, lookup or
// store read; only admitLookup makes a valid ticket, so a path that
// skips the lookup rule cannot enqueue.

// admitPath names the entry a ticket was taken at.
type admitPath string

const (
	pathCapture   admitPath = "capture"
	pathAnalyze   admitPath = "analyze"
	pathEnqueue   admitPath = "enqueue"
	pathBatch     admitPath = "batch"
	pathFeedSync  admitPath = "feed_sync"
	pathFeedsAll  admitPath = "feeds_sync_all"
	pathImporter  admitPath = "importer"
	pathInbox     admitPath = "inbox"
	pathTriage    admitPath = "triage"
	pathReprocess admitPath = "reprocess"
	pathRetry     admitPath = "retry"
)

// Admission thresholds. Constants: an operator never raises them.
const (
	// LookupsPerMinute is H1: every call to a job-creating path takes a
	// token at its entry, so dedup and idempotency answers are bounded.
	LookupsPerMinute = 600
	// PerScopePerMinute is B1: new work (a job, or an inbox object)
	// takes a token from its scope's bucket.
	PerScopePerMinute = 120
	// InstancePerMinute is B2: new work from restricted callers also
	// takes a token from the instance's bucket. The owner and system
	// callers neither take nor are refused one.
	InstancePerMinute = 600
	// PrincipalMaxPending is L1p: a scope with this many pending jobs
	// is refused new work (429) until some run. Half of MaxPending, so
	// one scope alone never makes the instance refuse the rest.
	PrincipalMaxPending = 250
	// MaxPending is L1: with this many pending jobs on the instance,
	// restricted callers are refused new work (503) until the count
	// drops below RecoverPending. The owner and system callers are not
	// refused: their own L1p share bounds them.
	MaxPending     = 500
	RecoverPending = 400
	// PendingRetryAfter is the fixed pause L1 and L1p refusals ask for.
	PendingRetryAfter = 60 * time.Second
)

// admitTicket is what admitLookup hands an entry: the caller's scope
// key and the path. The zero ticket is refused by every gate.
type admitTicket struct {
	scope admission.Scope
	path  admitPath
	valid bool
}

// admitter holds the admission state of one Service: the clock and the
// buckets.
type admitter struct {
	mu      sync.Mutex
	now     func() time.Time
	lookups *admission.Buckets

	// burstMu makes B1 and B2 one step: both are checked before either
	// is taken, so a refusal takes nothing.
	burstMu  sync.Mutex
	scopes   *admission.Buckets
	instance *admission.Buckets

	// hmacKey keys stored dedup keys (dedup.go); drawn per process.
	hmacKey   []byte
	dedupMu   [dedupLocks]sync.Mutex
	lastSweep time.Time

	// overloaded is L1's state: set when the pending count reaches
	// MaxPending, cleared when it drops below RecoverPending.
	overloaded bool

	eventsOnce sync.Once
	runtime    *runtimeEvents
}

// instanceKey is B2's one bucket.
const instanceKey = "instance"

// takeBurst takes scope's B1 token and, unless scope is exempt, a B2
// token; when either bucket is empty it takes neither.
func (a *admitter) takeBurst(scope admission.Scope) error {
	a.burstMu.Lock()
	defer a.burstMu.Unlock()
	key := scope.String()
	if ok, wait := a.scopes.Peek(key); !ok {
		return &admission.RateLimitedError{Scope: admission.ScopePrincipal,
			Limit: PerScopePerMinute, Window: time.Minute, RetryAfter: wait}
	}
	if !scope.Exempt() {
		if ok, wait := a.instance.Peek(instanceKey); !ok {
			return &admission.RateLimitedError{Scope: admission.ScopeInstance, RetryAfter: wait}
		}
		a.instance.Take(instanceKey)
	}
	a.scopes.Take(key)
	return nil
}

// observePending records the instance pending count and reports whether
// the instance is overloaded, with its hysteresis, and whether that
// changed.
func (a *admitter) observePending(total int) (overloaded, changed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	was := a.overloaded
	switch {
	case total >= MaxPending:
		a.overloaded = true
	case total < RecoverPending:
		a.overloaded = false
	}
	return a.overloaded, a.overloaded != was
}

func newAdmitter(now func() time.Time) *admitter {
	if now == nil {
		now = time.Now
	}
	a := &admitter{now: now, hmacKey: newDedupHMACKey()}
	clock := func() time.Time { return a.clock() }
	a.lookups = admission.NewBuckets(admission.Rule{PerMinute: LookupsPerMinute, Burst: LookupsPerMinute}, clock)
	a.scopes = admission.NewBuckets(admission.Rule{PerMinute: PerScopePerMinute, Burst: PerScopePerMinute}, clock)
	a.instance = admission.NewBuckets(admission.Rule{PerMinute: InstancePerMinute, Burst: InstancePerMinute}, clock)
	return a
}

func (a *admitter) clock() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now()
}

// admit is the service's admitter, made on first use.
func (s *Service) admit() *admitter {
	s.admitOnce.Do(func() {
		if s.admission == nil {
			s.admission = newAdmitter(nil)
		}
	})
	return s.admission
}

// SetAdmissionClock sets the clock admission's buckets and windows read;
// tests drive it. Buckets already filled keep their tokens.
func (s *Service) SetAdmissionClock(now func() time.Time) {
	a := s.admit()
	a.mu.Lock()
	a.now = now
	a.mu.Unlock()
}

// scopeOf is the caller's scope key. A system mark counts only with the
// unrestricted viewer: a restricted viewer carrying one keeps its
// principal key.
func scopeOf(ctx context.Context) admission.Scope {
	v, ok := sharing.FromContext(ctx)
	if !ok || v.IsUnrestricted() {
		if name := admission.SystemCaller(ctx); name != "" {
			return admission.Scope{Class: admission.ClassSystem, ID: name}
		}
		return admission.Scope{Class: admission.ClassOwner}
	}
	if v.PrincipalID() == "" {
		return admission.Scope{Class: admission.ClassUnresolved}
	}
	return admission.Scope{Class: admission.ClassPrincipal, ID: v.PrincipalID()}
}

// admitLookup resolves the caller's scope key and takes one lookup
// token. Called first at every entry.
func (s *Service) admitLookup(ctx context.Context, path admitPath) (admitTicket, error) {
	scope := scopeOf(ctx)
	if ok, wait := s.admit().lookups.Take(scope.String()); !ok {
		err := &admission.RateLimitedError{
			Scope: admission.ScopePrincipalLookup, Limit: LookupsPerMinute, Window: time.Minute, RetryAfter: wait,
		}
		s.noteRefusal(ctx, scope, err)
		return admitTicket{}, err
	}
	return admitTicket{scope: scope, path: path, valid: true}, nil
}

// errZeroTicket is the internal error a gate answers a ticket not made
// by admitLookup.
var errZeroTicket = errors.New("admission: no ticket")

// admitNew runs the gates for new work under t. Nothing is taken when
// it refuses.
func (s *Service) admitNew(ctx context.Context, t admitTicket) error {
	if !t.valid {
		return errZeroTicket
	}
	counts, err := s.store.Jobs().PendingCounts(ctx, t.scope.String(), s.admit().clock())
	if err != nil {
		return fmt.Errorf("admission: %w", err)
	}
	inScope, total := counts.InScope, counts.Total
	if inScope >= PrincipalMaxPending {
		err := &admission.RateLimitedError{Scope: admission.ScopePrincipalPending,
			Limit: PrincipalMaxPending, Pending: inScope, RetryAfter: PendingRetryAfter}
		s.noteRefusal(ctx, t.scope, err)
		return err
	}
	overloaded, changed := s.admit().observePending(total)
	s.noteOverload(ctx, changed, overloaded, total)
	if overloaded && !t.scope.Exempt() {
		ev := s.observed()
		ev.window.add(&ev.window.overloaded, ev.now())
		return &admission.OverloadedError{Pending: total, MaxPending: MaxPending, RetryAfter: PendingRetryAfter}
	}
	return s.takeBurst(ctx, t.scope)
}

// takeBurst takes the burst tokens of new work under scope, recording
// a refusal or the submission.
func (s *Service) takeBurst(ctx context.Context, scope admission.Scope) error {
	if err := s.admit().takeBurst(scope); err != nil {
		s.noteRefusal(ctx, scope, err)
		return err
	}
	s.noteSubmission(ctx, scope)
	return nil
}

// enqueueAdmitted admits job under t and enqueues it, recording the
// ticket's scope on it.
func (s *Service) enqueueAdmitted(ctx context.Context, t admitTicket, job *storage.Job) error {
	if err := s.admitNew(ctx, t); err != nil {
		return err
	}
	job.AdmissionScope = t.scope.String()
	return s.Queue.Enqueue(ctx, job)
}

// rerun is how rerunAdmitted re-runs a job.
type rerun int

const (
	// rerunReplay moves a failed job back to pending under its
	// idempotency key (counted as a replay).
	rerunReplay rerun = iota
	// rerunRetry is an explicit retry of a failed job.
	rerunRetry
)

// rerunAdmitted admits a re-run of job id under t, then replays or
// retries it. moved reports whether a replay moved the job (a replay of
// a job no longer failed moves nothing).
func (s *Service) rerunAdmitted(ctx context.Context, t admitTicket, id string, how rerun) (moved bool, err error) {
	if err := s.admitNew(ctx, t); err != nil {
		return false, err
	}
	switch how {
	case rerunReplay:
		moved, err := s.store.Jobs().Replay(ctx, id, t.scope.String())
		if moved {
			s.noteReplay(ctx, id)
		}
		return moved, err
	case rerunRetry:
		return true, s.Queue.Retry(ctx, id, t.scope.String())
	}
	return false, fmt.Errorf("admission: unknown rerun %d", how)
}

// enqueueReprocessAdmitted admits a reprocess task under t and enqueues
// it, recording the ticket's scope on it.
func (s *Service) enqueueReprocessAdmitted(ctx context.Context, t admitTicket, id, step string) (*storage.Job, error) {
	if err := s.admitNew(ctx, t); err != nil {
		return nil, err
	}
	return s.Queue.EnqueueReprocess(jobs.WithAdmissionScope(ctx, t.scope.String()), id, step)
}

// admitStore admits a write that stores an object and creates no
// pending job (the inbox): the burst rules only.
func (s *Service) admitStore(ctx context.Context, t admitTicket) error {
	if !t.valid {
		return errZeroTicket
	}
	return s.takeBurst(ctx, t.scope)
}
