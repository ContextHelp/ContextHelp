package cmd

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An analyze the server answers with an identical request's job prints
// that job and a note saying it was not run again and how to run it.
func TestAnalyzeDedupAnswerPrintsNote(t *testing.T) {
	dbPath := tempDB(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/analyze":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"job_id":"job_earlier","deduplicated":"content","duplicate_age_s":180}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfgPath := writeServerConfig(t, srv.URL, "tok")
	out, err := executeCommand("analyze", "same content", "-c", cfgPath, "-c", "storage.path="+dbPath)
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if !strings.Contains(out, "Job ID: job_earlier") {
		t.Errorf("output should carry the earlier job: %q", out)
	}
	if !strings.Contains(out, "note: same content as job job_earlier sent 3m ago; not run again (--no-dedup runs it)") {
		t.Errorf("output should carry the dedup note: %q", out)
	}
}

func TestPrintDedupNote(t *testing.T) {
	for _, tc := range []struct {
		age    int
		bypass bool
		want   string
	}{
		{45, false, "note: same content as job j sent 45s ago; not run again\n"},
		{600, true, "note: same content as job j sent 10m ago; not run again (--no-dedup runs it)\n"},
	} {
		var b bytes.Buffer
		printDedupNote(&b, "j", tc.age, tc.bypass)
		if b.String() != tc.want {
			t.Errorf("age %d: %q, want %q", tc.age, b.String(), tc.want)
		}
	}
}
