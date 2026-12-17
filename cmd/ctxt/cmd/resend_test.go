package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Resends wait for nothing in tests unless a test records the waits.
func init() {
	resendSleep = func(context.Context, time.Duration) error { return nil }
}

// recordWaits makes resends record their waits instead of sleeping.
func recordWaits(t *testing.T) *[]time.Duration {
	t.Helper()
	var waits []time.Duration
	prev := resendSleep
	resendSleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	t.Cleanup(func() { resendSleep = prev })
	return &waits
}

// stubAnalyze answers POST /api/v1/analyze with each status of answers in
// turn (the last repeats), and records the bodies.
type stubAnalyze struct {
	mu     sync.Mutex
	bodies []map[string]any
}

func (s *stubAnalyze) posts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

func (s *stubAnalyze) server(t *testing.T, answer func(n int, w http.ResponseWriter)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/analyze" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.bodies = append(s.bodies, body)
		n := len(s.bodies)
		s.mu.Unlock()
		answer(n, w)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func busy(w http.ResponseWriter, status int, retryAfter string) {
	w.Header().Set("Retry-After", retryAfter)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, `{"error":{"code":"RATE_LIMITED","message":"server busy: retry after `+retryAfter+`s"}}`)
}

func accepted(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, `{"job_id":"job_ok"}`)
}

// The server asks to wait 7 s: the capture waits 7 s and is sent once
// more, marked no_replay under the same key. Asked to wait 120 s, it
// stops at once with exit 64.
func TestCaptureWaitsOutRetryAfter(t *testing.T) {
	waits := recordWaits(t)
	var s stubAnalyze
	url := s.server(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			busy(w, http.StatusTooManyRequests, "7")
			return
		}
		accepted(w)
	})
	cfgPath := writeCaptureConfig(t, "server:\n  urls:\n    - "+url+"\n")
	out, err := executeCommand("capture", "wait for me", "-c", cfgPath)
	require.NoError(t, err, out)
	assert.Contains(t, out, "job_ok")
	assert.Equal(t, []time.Duration{7 * time.Second}, *waits)
	require.Equal(t, 2, s.posts())
	assert.Equal(t, s.bodies[0]["idempotency_key"], s.bodies[1]["idempotency_key"])
	assert.NotContains(t, s.bodies[0], "no_replay", "the first send is not a resend")
	assert.Equal(t, true, s.bodies[1]["no_replay"])

	var long stubAnalyze
	url = long.server(t, func(_ int, w http.ResponseWriter) { busy(w, http.StatusTooManyRequests, "120") })
	cfgPath = writeCaptureConfig(t, "server:\n  urls:\n    - "+url+"\n")
	_, err = executeCommand("capture", "too long a wait", "-c", cfgPath)
	assert.Equal(t, output.ExitRateLimited, ExitCodeFor(err), "%v", err)
	assert.Contains(t, err.Error(), "server busy: retry after 120s")
	assert.Equal(t, 1, long.posts())

	var over stubAnalyze
	url = over.server(t, func(_ int, w http.ResponseWriter) { busy(w, http.StatusServiceUnavailable, "5") })
	cfgPath = writeCaptureConfig(t, "server:\n  urls:\n    - "+url+"\n")
	_, err = executeCommand("capture", "still overloaded", "-c", cfgPath, "--max-retries", "1")
	assert.Equal(t, output.ExitTransient, ExitCodeFor(err), "%v", err)
	assert.Equal(t, 2, over.posts(), "--max-retries 1: one resend")
}

// A server failing every request stops the command after three tries
// in a row: exit 6, server unreachable, nothing more sent.
func TestCaptureStopsAfterThreeFailures(t *testing.T) {
	var s stubAnalyze
	url := s.server(t, func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) })
	cfgPath := writeCaptureConfig(t, "server:\n  urls:\n    - "+url+"\n")
	_, err := executeCommand("capture", "into the void", "-c", cfgPath, "--max-retries", "5")
	assert.Equal(t, output.ExitTransient, ExitCodeFor(err), "%v", err)
	assert.Contains(t, err.Error(), "server unreachable after 3 tries; stopping")
	assert.Equal(t, 3, s.posts())
}

// --max-retries outside 0-5 is refused before anything is sent.
func TestCaptureMaxRetriesRange(t *testing.T) {
	var s stubAnalyze
	url := s.server(t, func(_ int, w http.ResponseWriter) { accepted(w) })
	cfgPath := writeCaptureConfig(t, "server:\n  urls:\n    - "+url+"\n")
	for _, n := range []string{"-1", "6"} {
		_, err := executeCommand("capture", "x", "-c", cfgPath, "--max-retries", n)
		assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "--max-retries %s: %v", n, err)
	}
	_, err := executeCommand("analyze", "x", "-c", cfgPath, "--max-retries", "9")
	assert.Equal(t, output.ExitUsage, ExitCodeFor(err), "%v", err)
	assert.Zero(t, s.posts())
}

// dropFirst is a proxy in front of an instance: the first POST of path
// reaches the instance, then then() runs and the connection is dropped
// without an answer; every other request passes through. It records the
// POST bodies of path.
type dropFirst struct {
	target, path string
	then         func(answer []byte)
	mu           sync.Mutex
	bodies       []map[string]any
}

func (d *dropFirst) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	req, _ := http.NewRequestWithContext(r.Context(), r.Method, d.target+r.URL.RequestURI(), bytes.NewReader(body))
	req.Header = r.Header.Clone()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	first := false
	if r.Method == http.MethodPost && r.URL.Path == d.path {
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		d.mu.Lock()
		d.bodies = append(d.bodies, m)
		first = len(d.bodies) == 1
		d.mu.Unlock()
	}
	if first {
		d.then(answer)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return
	}
	for k, vs := range resp.Header {
		w.Header()[k] = vs
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(answer)
}

// The first send is accepted but its answer is lost, and the job fails.
// The automatic resend is marked no_replay, gets the failed job back and
// the instance does not re-run it: the command reports it failed and
// how to re-run it. A deliberate resend (no flag) re-runs it.
func TestCLIAutoRetryDoesNotReplayFailed(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		args       []string
	}{
		{"capture", "/api/v1/analyze", []string{"capture", "a lost answer"}},
		{"analyze", "/api/v1/analyze", []string{"analyze", "another lost answer"}},
		{"capture page", "/api/v1/capture/page", []string{"capture", "page", "https://example.com/lost", "--content-file", ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			var jobID string
			proxy := &dropFirst{target: db.Server.URL, path: tc.path, then: func(answer []byte) {
				var res struct {
					JobID string `json:"job_id"`
				}
				require.NoError(t, json.Unmarshal(answer, &res), string(answer))
				jobID = res.JobID
				require.NoError(t, db.Driver.Jobs().Fail(context.Background(), jobID, "provider down"))
			}}
			srv := httptest.NewServer(proxy)
			t.Cleanup(srv.Close)

			args := append(append([]string{}, tc.args...), "--server", srv.URL, "--idempotency-key", "lost-"+strings.ReplaceAll(tc.name, " ", "-"))
			if tc.name == "capture page" {
				args[4] = tempText(t, "page.txt", "the page text")
			}
			_, err := db.exec(args...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "job "+jobID+" failed: provider down; not re-run automatically")
			assert.Contains(t, err.Error(), `ctxt job retry `+jobID)

			require.Len(t, proxy.bodies, 2)
			assert.NotContains(t, proxy.bodies[0], "no_replay")
			assert.Equal(t, true, proxy.bodies[1]["no_replay"], "the automatic resend is marked")
			job, err := db.Driver.Jobs().Get(context.Background(), jobID)
			require.NoError(t, err)
			assert.Equal(t, storage.JobFailed, job.Status)
			assert.Zero(t, job.ReplayCount, "no replay")

			args[len(args)-4] = "--server"
			args[len(args)-3] = db.Server.URL
			out, err := db.exec(args...)
			require.NoError(t, err, out)
			assert.Contains(t, out, jobID)
			job, err = db.Driver.Jobs().Get(context.Background(), jobID)
			require.NoError(t, err)
			assert.Equal(t, 1, job.ReplayCount, "a deliberate resend re-runs it")
		})
	}
}

// An importer run the server refuses with Retry-After is waited out and
// asked for again; a 502 is not resent (a run may have started).
func TestImporterServerRunWaitsOutRetryAfter(t *testing.T) {
	waits := recordWaits(t)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/importers/slack/run" {
			http.NotFound(w, r)
			return
		}
		switch n.Add(1) {
		case 1:
			busy(w, http.StatusTooManyRequests, "3")
		case 2:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"run_id":"run_1","status":"pending","pipeline":"text.short"}`)
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(srv.Close)
	cfgPath := writeCaptureConfig(t, "server:\n  urls:\n    - "+srv.URL+"\n")
	out, err := executeCommand("import", "slack", "--server-dir", "/srv/exports/slack", "-c", cfgPath)
	require.NoError(t, err, out)
	assert.Contains(t, out, "run_1")
	assert.Equal(t, []time.Duration{3 * time.Second}, *waits)

	_, err = executeCommand("import", "slack", "--server-dir", "/srv/exports/slack", "-c", cfgPath)
	require.Error(t, err)
	assert.EqualValues(t, 3, n.Load(), "a 502 is not resent")
}
