package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"hop.top/kit/go/console/output"
)

// admittingServer stands in for /import under admission: each request
// admits at most budget() of its rows, in order, and answers where it
// stopped with Retry-After 7. It records every row it admitted.
type admittingServer struct {
	mu       sync.Mutex
	budget   func(round int) int
	round    int
	sizes    []int
	admitted []string
}

func (a *admittingServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	lines := strings.Split(strings.TrimSpace(body.Content), "\n")
	a.mu.Lock()
	defer a.mu.Unlock()
	n := min(a.budget(a.round), len(lines))
	a.round++
	a.sizes = append(a.sizes, len(lines))
	a.admitted = append(a.admitted, lines[:n]...)
	w.Header().Set("Content-Type", "application/json")
	if n == 0 {
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"RATE_LIMITED","message":"too many requests"}}`))
		return
	}
	ans := map[string]any{"batch_id": fmt.Sprintf("batch_%d", a.round), "total": len(lines), "completed": n}
	if n < len(lines) {
		w.Header().Set("Retry-After", "7")
		ans["status"], ans["not_admitted_from"], ans["not_admitted_code"], ans["retry_after_s"] = "partial", n, "RATE_LIMITED", 7
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(ans)
}

func writeRecords(t *testing.T, n int) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "{\"content\":\"record %d\"}\n", i)
	}
	f := filepath.Join(t.TempDir(), "records.jsonl")
	if err := os.WriteFile(f, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

// fakeImportSleep records the waits instead of sleeping.
func fakeImportSleep(t *testing.T) *[]time.Duration {
	t.Helper()
	var waits []time.Duration
	orig := importSleep
	importSleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	t.Cleanup(func() { importSleep = orig })
	return &waits
}

// A 300-record import goes out in requests of at most 100 rows; when
// the server admits part of one it waits Retry-After and resumes from
// the row it named; every record is admitted exactly once, exit 0.
func TestAdmissionBatchImportResumes(t *testing.T) {
	waits := fakeImportSleep(t)
	srv := &admittingServer{budget: func(round int) int { return []int{100, 20, 0, 100, 100, 100}[min(round, 5)] }}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	out, err := executeCommand("import", "batch", "--file", writeRecords(t, 300), "--server", ts.URL)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(srv.admitted) != 300 {
		t.Fatalf("admitted %d rows, want 300", len(srv.admitted))
	}
	for i, line := range srv.admitted {
		if want := fmt.Sprintf("{\"content\":\"record %d\"}", i); line != want {
			t.Fatalf("row %d = %s, want %s (sent twice or skipped)", i, line, want)
		}
	}
	for _, n := range srv.sizes {
		if n > importChunkRows {
			t.Errorf("a request carried %d rows", n)
		}
	}
	if len(*waits) != 2 || (*waits)[0] != 7*time.Second || (*waits)[1] != 7*time.Second {
		t.Errorf("waits %v, want two of 7s", *waits)
	}
	if !strings.Contains(out, "Records queued: 300") {
		t.Errorf("output %q", out)
	}
}

// A server that admits nothing three rounds in a row ends the import:
// exit 64, saying how far it got.
func TestAdmissionBatchImportGivesUp(t *testing.T) {
	waits := fakeImportSleep(t)
	srv := &admittingServer{budget: func(round int) int { return []int{100, 0, 0, 0}[min(round, 3)] }}
	ts := httptest.NewServer(srv)
	defer ts.Close()
	_, err := executeCommand("import", "batch", "--file", writeRecords(t, 300), "--server", ts.URL)
	var oe *output.Error
	if !errors.As(err, &oe) || oe.ExitCode != 64 {
		t.Fatalf("err %v, want exit 64", err)
	}
	if !strings.Contains(oe.Message, "100 of 300 records queued, resend from row 101") {
		t.Errorf("message %q", oe.Message)
	}
	if len(*waits) != 2 || srv.round != 4 {
		t.Errorf("waits %v over %d requests, want 2 waits over 4 requests", *waits, srv.round)
	}
}
