// Package backoff draws retry delays with full jitter over kit's
// exponential backoff cap.
//
// kit's util.RetryConfig computes the cap min(base·2^n, max) but draws its
// jitter from the global math/rand, which a test cannot pin. Policy keeps
// kit's cap and takes the random draw from an injectable Int63n, so a test
// reaches both ends of [0, cap].
package backoff

import (
	"math/rand"
	"time"

	"hop.top/kit/go/core/util"
)

// Policy is a capped exponential backoff with full jitter: the delay for
// attempt n (0-indexed) is drawn uniformly from [0, cap(n)], where cap(n)
// is Config's unjittered Backoff(n). Config.Jitter is ignored.
type Policy struct {
	Config util.RetryConfig
	// Int63n draws from [0, n). Nil uses math/rand.Int63n.
	Int63n func(int64) int64
}

// Cap is the upper end of attempt's delay range.
func (p Policy) Cap(attempt int) time.Duration {
	c := p.Config
	c.Jitter = false
	return c.Backoff(attempt)
}

// Delay draws attempt's delay from [0, Cap(attempt)], both ends included.
func (p Policy) Delay(attempt int) time.Duration {
	limit := int64(p.Cap(attempt))
	if limit <= 0 {
		return 0
	}
	draw := p.Int63n
	if draw == nil {
		draw = rand.Int63n // #nosec G404 -- retry jitter spreads load; it guards nothing
	}
	return time.Duration(draw(limit + 1))
}

// Job retry delays: retry n of a failed run waits up to
// min(5 s·2^n, 5 min). With the default 3 retries the last one starts at
// most 5 + 10 + 20 s after the first failure.
const (
	JobRetryBase = 5 * time.Second
	JobRetryMax  = 5 * time.Minute
)

// JobRetry is the policy the job worker spaces a failed run's retries
// with.
func JobRetry() Policy {
	return Policy{Config: util.RetryConfig{BaseDelay: JobRetryBase, MaxDelay: JobRetryMax}}
}
