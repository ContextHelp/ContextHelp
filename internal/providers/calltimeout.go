package providers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// llmCallTimeout bounds one model call when neither the run nor the
// role's config sets a timeout: a local model may take minutes to answer,
// a hung server must not hold a job forever.
const llmCallTimeout = config.DefaultLLMCallTimeout

type callTimeoutKey struct{}

// WithCallTimeout returns ctx carrying d as the deadline of each model
// call (llm, vision, summarization) made under it: a run's --llm-timeout.
// It wins over every providers.<role>.timeout. d <= 0 leaves ctx as is.
func WithCallTimeout(ctx context.Context, d time.Duration) context.Context {
	if d <= 0 {
		return ctx
	}
	return context.WithValue(ctx, callTimeoutKey{}, d)
}

// CallTimeoutOf is the per-run call timeout ctx carries, if any.
func CallTimeoutOf(ctx context.Context) (time.Duration, bool) {
	d, ok := ctx.Value(callTimeoutKey{}).(time.Duration)
	return d, ok && d > 0
}

// callTimeout is the deadline of one call: the run's (WithCallTimeout),
// else the role's configured one, else llmCallTimeout.
func callTimeout(ctx context.Context, configured time.Duration) time.Duration {
	if d, ok := CallTimeoutOf(ctx); ok {
		return d
	}
	if configured > 0 {
		return configured
	}
	return llmCallTimeout
}

// callDeadline bounds ctx by d for one call. The returned func reports
// err with the bound named when the call ran out of it, so the operator
// sees which setting to raise (role is the providers.<role> section of the
// call), and returns err unchanged otherwise.
func callDeadline(ctx context.Context, role string, d time.Duration) (context.Context, context.CancelFunc, func(error) error) {
	parent := ctx
	run, fromRun := CallTimeoutOf(ctx)
	fromRun = fromRun && run == d
	ctx, cancel := context.WithTimeout(ctx, d)
	explain := func(err error) error {
		if err == nil || parent.Err() != nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return err
		}
		return &CallTimeoutError{Timeout: d, Role: role, FromRun: fromRun, Err: err}
	}
	return ctx, cancel, explain
}

// CallTimeoutError is a model call that ran out of its deadline.
type CallTimeoutError struct {
	Timeout time.Duration
	// Role is the providers.<role> section of the call.
	Role string
	// FromRun is true when the bound came from the run (--llm-timeout),
	// not from config.
	FromRun bool
	Err     error
}

func (e *CallTimeoutError) Error() string {
	if e.FromRun {
		return fmt.Sprintf("call timed out after %s (raise --llm-timeout): %v", e.Timeout, e.Err)
	}
	role := e.Role
	if role == "" {
		role = "<role>"
	}
	return fmt.Sprintf("call timed out after %s (raise providers.%s.timeout, or pass --llm-timeout): %v", e.Timeout, role, e.Err)
}

func (e *CallTimeoutError) Unwrap() error { return e.Err }
