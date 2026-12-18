package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/contentenc"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/watcher"
)

// watch attributes what it submits to the profile it runs under.
func TestWatchIngesterStampsProfile(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"job_id":"j1"}`))
	}))
	defer srv.Close()
	c, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"growth", ""} {
		body = nil
		if _, err := (watchIngester{c: c, profile: want}).Analyze(context.Background(), watcher.Request{Content: "x", Type: "text", Source: "f"}); err != nil {
			t.Fatal(err)
		}
		got, _ := body["profile"].(string)
		if got != want {
			t.Errorf("profile = %q, want %q", got, want)
		}
	}
}

// A binary file the watcher reads reaches dpkms byte for byte: the
// ingester base64-encodes it and the server-side decode restores it.
func TestWatchIngesterSendsBinaryIntact(t *testing.T) {
	bin := []byte{0x25, 'P', 'D', 'F', 0x2d, 0xff, 0xfe, 0x00, 0x80, 0xc3, 0x28}
	path := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(path, bin, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"job_id":"j1"}`))
	}))
	defer srv.Close()
	c, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (watchIngester{c: c}).Analyze(context.Background(), watcher.Request{Content: string(data), Type: "file", Source: "watch:x"}); err != nil {
		t.Fatal(err)
	}
	enc, _ := body["content_encoding"].(string)
	content, _ := body["content"].(string)
	got, err := contentenc.Decode(content, enc)
	if err != nil || enc != "base64" || !bytes.Equal([]byte(got), bin) {
		t.Fatalf("encoding %q, decoded %x, err %v; want base64 %x", enc, got, err, bin)
	}
}

// A dedup answer naming an earlier job that ended without a result is
// an error, not a hand-off: the watch records that the job failed (or
// was cancelled) and how to run the content again, and no job ID.
func TestWatchIngesterDedupOnEndedJobFails(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   []string
		absent string
	}{
		{"failed", []string{"job j_old failed: parse: bad header", "same content", `"ctxt job retry j_old"`, "send it again after"}, ""},
		{"cancelled", []string{"job j_old was cancelled", "same content", "send it again after"}, "job retry"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet && r.URL.Path == "/api/v1/jobs/j_old" {
					_, _ = w.Write([]byte(`{"id":"j_old","status":"failed","error":"parse: bad header"}`))
					return
				}
				_, _ = w.Write([]byte(`{"job_id":"j_old","deduplicated":"content","duplicate_age_s":12,"status":"` + tc.status + `"}`))
			}))
			defer srv.Close()
			c, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: srv.URL})
			if err != nil {
				t.Fatal(err)
			}
			id, err := (watchIngester{c: c}).Analyze(context.Background(), watcher.Request{Content: "x", Type: "text", Source: "f"})
			if err == nil {
				t.Fatalf("Analyze = %q, nil; want the ended job reported as an error", id)
			}
			if id != "" {
				t.Errorf("job ID = %q, want none for a job that was not run", id)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q missing %q", err, w)
				}
			}
			if tc.absent != "" && strings.Contains(err.Error(), tc.absent) {
				t.Errorf("error %q has %q", err, tc.absent)
			}
		})
	}
}
