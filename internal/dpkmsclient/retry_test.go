package dpkmsclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hop.top/kit/go/console/output"
)

// statusServer answers each request with the next status of statuses
// (the last repeats); a 429 or 503 carries Retry-After: 1. It counts
// requests.
func statusServer(t *testing.T, statuses ...int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		i := int(n.Add(1)) - 1
		st := statuses[min(i, len(statuses)-1)]
		if st == http.StatusTooManyRequests || st == http.StatusServiceUnavailable {
			w.Header().Set("Retry-After", "1")
		}
		w.WriteHeader(st)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func noSleep(context.Context, time.Duration) error { return nil }

func exitOf(err error) int {
	var e *output.Error
	if errors.As(err, &e) {
		return e.ExitCode
	}
	return -1
}

// Three failures in a row, over separate requests of one client, stop
// it: the third answers server unreachable (exit 6) and nothing more is
// sent.
func TestServerBreakerStopsAfterThreeFailures(t *testing.T) {
	srv, n := statusServer(t, http.StatusInternalServerError)
	c, err := New(Endpoint{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if err := c.Get(context.Background(), "/x", nil, nil); err == nil || strings.Contains(err.Error(), "unreachable after") {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	err = c.Get(context.Background(), "/x", nil, nil)
	if exitOf(err) != output.ExitTransient || !strings.Contains(err.Error(), "server unreachable after 3 tries; stopping") {
		t.Fatalf("third failure: exit %d %v", exitOf(err), err)
	}
	err = c.Get(context.Background(), "/x", nil, nil)
	if !strings.Contains(err.Error(), "server unreachable after 3 tries") || n.Load() != 3 {
		t.Fatalf("after the stop: %v, %d requests", err, n.Load())
	}
}

// An answer between failures starts the count again, and a 503 asking
// to wait is not a failure.
func TestServerBreakerCountsFailuresInARow(t *testing.T) {
	srv, n := statusServer(t, 500, 500, 200, 500, 503, 500, 200)
	c, _ := New(Endpoint{URL: srv.URL})
	for i := 0; i < 7; i++ {
		err := c.Get(context.Background(), "/x", nil, nil)
		if err != nil && strings.Contains(err.Error(), "unreachable after") {
			t.Fatalf("request %d stopped the client: %v", i+1, err)
		}
	}
	if n.Load() != 7 {
		t.Fatalf("%d requests, want 7", n.Load())
	}
}

// Only a request with Resend is resent; the resend sends Resend.
func TestResendOnlyWhenAllowed(t *testing.T) {
	srv, n := statusServer(t, 429, 202)
	p := DefaultRetryPolicy(2)
	p.Sleep = noSleep
	c, _ := New(Endpoint{URL: srv.URL}, WithRetry(p))
	err := c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/x", Body: map[string]any{"a": 1}}, nil)
	if exitOf(err) != output.ExitRateLimited || n.Load() != 1 {
		t.Fatalf("no Resend: exit %d %v, %d requests", exitOf(err), err, n.Load())
	}

	srv, n = statusServer(t, 429, 502, 202)
	c, _ = New(Endpoint{URL: srv.URL}, WithRetry(p))
	if err := c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/x", Body: 1, Resend: 2}, nil); err != nil || n.Load() != 3 {
		t.Fatalf("with Resend: %v, %d requests", err, n.Load())
	}
}

// A submission that reached no server (connection refused) is not resent,
// even when the request allows a resend: it fails at once with the
// cannot-connect exit code 70.
func TestNoResendWhenNoServerAnswered(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	sleeps := 0
	p := DefaultRetryPolicy(2)
	p.Sleep = func(context.Context, time.Duration) error { sleeps++; return nil }
	c, _ := New(Endpoint{URL: url}, WithRetry(p))
	err := c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/x", Body: 1, Resend: 2}, nil)
	if exitOf(err) != output.ExitPrerequisite {
		t.Fatalf("exit %d, want %d: %v", exitOf(err), output.ExitPrerequisite, err)
	}
	if sleeps != 0 {
		t.Fatalf("%d resend waits, want none", sleeps)
	}
}

// A resend after a failure waits a jittered delay up to 1 s, then up to
// 2 s: the draw pinned to the top of its range shows the caps.
func TestResendBackoffStartsAtOneSecond(t *testing.T) {
	srv, n := statusServer(t, 502, 502, 202)
	var waits []time.Duration
	p := DefaultRetryPolicy(2)
	p.Backoff.Int63n = func(n int64) int64 { return n - 1 }
	p.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	c, _ := New(Endpoint{URL: srv.URL}, WithRetry(p))
	if err := c.Do(context.Background(), Request{Method: http.MethodPost, Path: "/x", Body: 1, Resend: 2}, nil); err != nil || n.Load() != 3 {
		t.Fatalf("resends: %v, %d requests", err, n.Load())
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != 2*time.Second {
		t.Fatalf("waits = %v, want [1s 2s]", waits)
	}
}
