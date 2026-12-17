package dpkmsclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	charmlog "charm.land/log/v2"
	"hop.top/kit/go/console/output"
	"hop.top/kit/go/core/breaker"
	"hop.top/kit/go/core/util"

	"github.com/ideacrafterslabs/ctxt/internal/backoff"
)

// ServerFailures is how many network failures or 5xx answers in a row,
// within one command, stop it: the server is taken as unreachable and
// nothing more is sent to it (exit 6).
const ServerFailures = 3

// MaxRetryAfter is the longest Retry-After a client waits out on its
// own; a longer one is reported (exit 64 for 429, 6 for 503).
const MaxRetryAfter = 60 * time.Second

// DefaultRetries and MaxRetries bound --max-retries: resends after the
// first try.
const (
	DefaultRetries = 2
	MaxRetries     = 5
)

// Backoff before resending after a network failure or a 5xx answer
// without Retry-After: full jitter up to 1 s, 2 s, ... capped at 30 s.
const (
	resendBase = time.Second
	resendMax  = 30 * time.Second
)

// RetryPolicy is how a Client resends a request on its own (WithRetry).
// Only a request with Resend set is resent: a 429 or 503 answer whose
// Retry-After is at most MaxRetryAfter is waited out; a request that
// failed after connecting, or another 5xx, is resent after Backoff. A
// request that reached no server is not resent. Every resend sends Resend as
// the body (with no_replay set, so a failed job is not re-run).
type RetryPolicy struct {
	// Max is how many resends follow the first try; 0 sends once.
	Max int
	// Backoff is the delay before a resend after a failure.
	Backoff backoff.Policy
	// Sleep waits d or until ctx ends; nil sleeps for real.
	Sleep func(ctx context.Context, d time.Duration) error
}

// DefaultRetryPolicy resends up to max times with the default backoff.
func DefaultRetryPolicy(max int) RetryPolicy {
	return RetryPolicy{
		Max:     max,
		Backoff: backoff.Policy{Config: util.RetryConfig{BaseDelay: resendBase, MaxDelay: resendMax}},
	}
}

// WithRetry makes the client resend as p says.
func WithRetry(p RetryPolicy) Option {
	return func(o *options) { o.retry = &p }
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// breakersMu serializes the replace-and-register of a server breaker:
// kit's registry refuses a second breaker under a name.
var breakersMu sync.Mutex

// newServerBreaker is a fresh breaker for the server at shown, opening
// after ServerFailures failures in a row and staying open for the rest
// of the command. Kit's registry names it by the server; a later client
// of the same server replaces the entry, as each command run starts
// afresh. Its transitions are not logged: the command reports the stop.
func newServerBreaker(shown string) breaker.Breaker {
	name := "dpkms.server " + shown
	breakersMu.Lock()
	defer breakersMu.Unlock()
	breaker.Unregister(name)
	return breaker.New(name,
		breaker.WithCircuit(breaker.CircuitOpts{FailureThreshold: ServerFailures, Delay: 24 * time.Hour}),
		breaker.Logger(charmlog.New(io.Discard)))
}

// unreachable is the error of a command stopped by the server breaker.
func (c *Client) unreachable(last error) error {
	err := fmt.Errorf("dpkms at %s: server unreachable after %d tries; stopping", c.shown, ServerFailures)
	if last != nil {
		err = fmt.Errorf("%w: %w", err, last)
	}
	e := output.WrapError(err, output.CodeTransient, output.ExitTransient)
	e.SuggestedFix = "check that dpkms is running and reachable, then run the command again"
	return e
}

// serverFailed reports whether err is a failure the server breaker
// counts: no answer (not a cancelled request), or a 5xx that is not the
// server asking to wait (a 503 with Retry-After).
func serverFailed(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	var re *RemoteError
	if !errors.As(err, &re) {
		return true
	}
	if _, wait := RetryAfterOf(err); wait {
		return false
	}
	return re.StatusCode >= http.StatusInternalServerError
}

// resendAfter is how long to wait before resending r after err on try
// attempt (0 is the first), and whether to resend at all.
func (c *Client) resendAfter(ctx context.Context, r Request, err error, attempt int) (time.Duration, bool) {
	p := c.retry
	if p == nil || r.Resend == nil || attempt >= p.Max || ctx.Err() != nil {
		return 0, false
	}
	if wait, ok := RetryAfterOf(err); ok {
		return wait, wait <= MaxRetryAfter
	}
	if r.ResendOnlyWhenAsked || !serverFailed(ctx, err) || neverConnected(err) {
		return 0, false
	}
	return p.Backoff.Delay(attempt + 1), true
}

// neverConnected reports a request that reached no server (refused,
// unroutable, TLS): it is not resent, so a command against a stopped
// instance still exits 70 at once.
func neverConnected(err error) bool {
	var re *RemoteError
	if errors.As(err, &re) {
		return false
	}
	var oe *output.Error
	return errors.As(err, &oe) && oe.Code == output.CodePrerequisite
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.retry != nil && c.retry.Sleep != nil {
		return c.retry.Sleep(ctx, d)
	}
	return sleepCtx(ctx, d)
}
