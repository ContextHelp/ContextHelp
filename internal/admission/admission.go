// Package admission holds what the service's submission admission is
// built from: scope keys, the system-caller mark, the token buckets and
// the refusal errors. The rules themselves (which path takes which
// token) live in internal/service/admission.go.
package admission

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"
)

// Class is the kind of caller a scope key names.
type Class string

const (
	// ClassOwner is the unrestricted viewer without a system mark.
	ClassOwner Class = "owner"
	// ClassSystem is the unrestricted viewer carrying a system mark.
	ClassSystem Class = "system"
	// ClassPrincipal is a restricted viewer with a resolved principal.
	ClassPrincipal Class = "principal"
	// ClassUnresolved is every restricted viewer whose principal did not
	// resolve; they share one key.
	ClassUnresolved Class = "unresolved"
)

// Scope is a scope key: a (class, id) pair. Its text form is class:id,
// or the class alone when there is no id, so no two scopes share a text
// form: principal:unresolved is not unresolved.
type Scope struct {
	Class Class
	ID    string
}

// String is the scope's text form, the one stored in jobs.admission_scope.
func (s Scope) String() string {
	if s.ID == "" {
		return string(s.Class)
	}
	return string(s.Class) + ":" + s.ID
}

// IsZero reports whether s names no caller.
func (s Scope) IsZero() bool { return s.Class == "" }

// Exempt reports whether s is exempt from the instance-wide rules (B2,
// L1): the owner and system callers are.
func (s Scope) Exempt() bool { return s.Class == ClassOwner || s.Class == ClassSystem }

type systemKey struct{}

// WithSystemCaller marks ctx as a system caller named name: an
// in-process caller acting with no request behind it. The mark is
// honoured only with the unrestricted viewer.
func WithSystemCaller(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, systemKey{}, name)
}

// SystemCaller is the system mark on ctx, "" when there is none.
func SystemCaller(ctx context.Context) string {
	name, _ := ctx.Value(systemKey{}).(string)
	return name
}

// Rule is one token bucket's size: Burst tokens, refilled at PerMinute.
type Rule struct {
	PerMinute int
	Burst     int
}

// Buckets is one token bucket per key, refilled continuously on the
// injected clock.
type Buckets struct {
	rule Rule
	now  func() time.Time

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	seen   time.Time
}

// sweepEvery bounds how often idle buckets are dropped.
const sweepEvery = 5 * time.Minute

// NewBuckets returns buckets of rule on clock now (nil: time.Now).
func NewBuckets(rule Rule, now func() time.Time) *Buckets {
	if now == nil {
		now = time.Now
	}
	return &Buckets{rule: rule, now: now, buckets: map[string]*bucket{}}
}

// Rule is the buckets' size.
func (b *Buckets) Rule() Rule { return b.rule }

// Take takes one token from key's bucket. When it is empty it takes
// nothing and reports how long until a token is there.
func (b *Buckets) Take(key string) (ok bool, retryAfter time.Duration) {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sweep(now)
	bk := b.refill(key, now)
	if bk.tokens >= 1 {
		bk.tokens--
		return true, 0
	}
	return false, b.wait(bk)
}

// Peek reports, without taking a token, whether key's bucket holds one
// and how long until it does.
func (b *Buckets) Peek(key string) (ok bool, retryAfter time.Duration) {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	bk := b.refill(key, now)
	if bk.tokens >= 1 {
		return true, 0
	}
	return false, b.wait(bk)
}

func (b *Buckets) refill(key string, now time.Time) *bucket {
	bk, found := b.buckets[key]
	if !found {
		bk = &bucket{tokens: float64(b.rule.Burst), seen: now}
		b.buckets[key] = bk
	}
	perSec := float64(b.rule.PerMinute) / 60
	if d := now.Sub(bk.seen).Seconds(); d > 0 {
		bk.tokens = math.Min(float64(b.rule.Burst), bk.tokens+d*perSec)
		bk.seen = now
	}
	return bk
}

func (b *Buckets) wait(bk *bucket) time.Duration {
	perSec := float64(b.rule.PerMinute) / 60
	if perSec <= 0 {
		return time.Minute
	}
	return time.Duration(math.Ceil((1 - bk.tokens) / perSec * float64(time.Second)))
}

// sweep drops buckets that have been full again for a while.
func (b *Buckets) sweep(now time.Time) {
	if now.Sub(b.lastSweep) < sweepEvery {
		return
	}
	b.lastSweep = now
	full := time.Duration(float64(b.rule.Burst) / float64(max(b.rule.PerMinute, 1)) * float64(time.Minute))
	for k, bk := range b.buckets {
		if now.Sub(bk.seen) >= full {
			delete(b.buckets, k)
		}
	}
}

// Refusal scopes, the details.scope of a 429.
const (
	ScopePrincipal        = "principal"
	ScopeInstance         = "instance"
	ScopePrincipalLookup  = "principal_lookup"
	ScopePrincipalPending = "principal_pending"
)

// ErrRateLimited is what every *RateLimitedError wraps.
var ErrRateLimited = errors.New("rate limited")

// ErrOverloaded is what every *OverloadedError wraps.
var ErrOverloaded = errors.New("server overloaded")

// ErrProviderUnavailable is what every *ProviderUnavailableError wraps.
var ErrProviderUnavailable = errors.New("provider unavailable")

// RateLimitedError is a 429 refusal: nothing was looked up or enqueued.
type RateLimitedError struct {
	// Scope is the refused rule: ScopePrincipal, ScopeInstance,
	// ScopePrincipalLookup or ScopePrincipalPending.
	Scope string
	// Limit and Window describe the rule; zero for ScopeInstance, whose
	// figures describe other tenants.
	Limit  int
	Window time.Duration
	// Pending is the caller's own pending count (ScopePrincipalPending).
	Pending    int
	RetryAfter time.Duration
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("rate limited (%s): retry after %ds", e.Scope, RetryAfterSeconds(e.RetryAfter))
}

// Unwrap makes errors.Is(err, ErrRateLimited) hold.
func (e *RateLimitedError) Unwrap() error { return ErrRateLimited }

// RetryAfterHint is the wait the refusal asks for.
func (e *RateLimitedError) RetryAfterHint() time.Duration { return e.RetryAfter }

// OverloadedError is a 503 refusal: the instance holds too many pending
// jobs.
type OverloadedError struct {
	// Pending and MaxPending are instance-wide: a transport shows them to
	// the owner only.
	Pending    int
	MaxPending int
	RetryAfter time.Duration
}

func (e *OverloadedError) Error() string {
	return fmt.Sprintf("server overloaded: retry after %ds", RetryAfterSeconds(e.RetryAfter))
}

// Unwrap makes errors.Is(err, ErrOverloaded) hold.
func (e *OverloadedError) Unwrap() error { return ErrOverloaded }

// RetryAfterHint is the wait the refusal asks for.
func (e *OverloadedError) RetryAfterHint() time.Duration { return e.RetryAfter }

// ProviderUnavailableError is a 503 refusal of a replay: the failed job
// it would re-run needs a provider whose breaker is open. The job stays
// failed; asked again once the breaker half-opens, it is re-run.
type ProviderUnavailableError struct {
	// Provider is the breaker's name (provider.llm, provider.embedder).
	Provider string
	// OpenUntil is when the breaker half-opens.
	OpenUntil  time.Time
	RetryAfter time.Duration
}

func (e *ProviderUnavailableError) Error() string {
	return fmt.Sprintf("provider unavailable (%s): retry after %ds", e.Provider, RetryAfterSeconds(e.RetryAfter))
}

// Unwrap makes errors.Is(err, ErrProviderUnavailable) hold.
func (e *ProviderUnavailableError) Unwrap() error { return ErrProviderUnavailable }

// RetryAfterHint is the wait the refusal asks for.
func (e *ProviderUnavailableError) RetryAfterHint() time.Duration { return e.RetryAfter }

// RetryAfter is the wait err asks for, when it carries one anywhere in
// its chain.
func RetryAfter(err error) (time.Duration, bool) {
	var hint interface{ RetryAfterHint() time.Duration }
	if errors.As(err, &hint) {
		return hint.RetryAfterHint(), true
	}
	return 0, false
}

// RetryAfterSeconds is d as a Retry-After value: whole seconds, rounded
// up, never below one.
func RetryAfterSeconds(d time.Duration) int {
	return max(int(math.Ceil(d.Seconds())), 1)
}

// Refused reports whether err is an admission refusal: nothing was
// enqueued or re-run, and the caller may ask again after Retry-After.
func Refused(err error) bool {
	return errors.Is(err, ErrRateLimited) || errors.Is(err, ErrOverloaded) || errors.Is(err, ErrProviderUnavailable)
}
