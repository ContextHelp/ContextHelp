package http

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
)

// ReadLimiter limits what one non-owner principal reads (ADR-089 D10):
// a token bucket on its read requests (objects, search, MCP) and a cap
// on its concurrent event streams. The owner is exempt. The ceremonies'
// per-address limiter (LimitByAddr) is the same bucket keyed by address.
type ReadLimiter struct {
	rate    *AddrLimiter
	streams int

	mu   sync.Mutex
	open map[string]int
}

// NewReadLimiter returns a limiter allowing perMinute read requests and
// streams concurrent event streams for each principal; zero disables
// that limit. now is the clock, nil means time.Now.
func NewReadLimiter(perMinute, streams int, now func() time.Time) *ReadLimiter {
	l := &ReadLimiter{streams: streams, open: map[string]int{}}
	if perMinute > 0 {
		l.rate = NewAddrLimiter(perMinute, time.Minute, now)
	}
	return l
}

// Middleware returns the limiting middleware: stream selects the
// concurrent-connection cap (the event stream) over the request rate.
// It runs after authentication; a request with no principal passes.
func (l *ReadLimiter) Middleware(stream bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := authn.FromContext(r.Context())
			if !ok || p.IsOwner() {
				next.ServeHTTP(w, r)
				return
			}
			if stream {
				if l.streams <= 0 || l.acquire(p.ID) {
					if l.streams > 0 {
						defer l.release(p.ID)
					}
					next.ServeHTTP(w, r)
					return
				}
				limited(w, 5*time.Second, "too many open event streams for this principal")
				return
			}
			if l.rate != nil {
				if ok, retry := l.rate.Allow(p.ID); !ok {
					limited(w, retry, "too many reads for this principal; try again shortly")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (l *ReadLimiter) acquire(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[id] >= l.streams {
		return false
	}
	l.open[id]++
	return true
}

func (l *ReadLimiter) release(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[id]--; l.open[id] <= 0 {
		delete(l.open, id)
	}
}

func limited(w http.ResponseWriter, retry time.Duration, msg string) {
	secs := max(int(math.Ceil(retry.Seconds())), 1)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.Header().Set("Cache-Control", "no-store")
	WriteError(w, http.StatusTooManyRequests, CodeRateLimited, msg)
}
