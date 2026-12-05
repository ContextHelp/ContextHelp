package cmd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"hop.top/kit/go/console/output"
)

type feedAPIRecorder struct {
	mu     sync.Mutex
	bodies map[string][]map[string]any
	status map[string]int
}

func (r *feedAPIRecorder) sent(key string) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.bodies[key]
}

func startFeedSettingsServer(t *testing.T) (*httptest.Server, *feedAPIRecorder) {
	t.Helper()
	rec := &feedAPIRecorder{bodies: map[string][]map[string]any{}, status: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		rec.mu.Lock()
		rec.bodies[key] = append(rec.bodies[key], body)
		forced := rec.status[key]
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if forced != 0 {
			w.WriteHeader(forced)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "INVALID_REQUEST", "message": "invalid language"}})
			return
		}
		switch key {
		case "POST /api/v1/feeds":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": "feed_new123"})
		case "GET /api/v1/feeds":
			_ = json.NewEncoder(w).Encode([]feedResponse{{ID: "feed_001", URL: "https://example.com/feed.xml", Status: "active"}})
		case "PATCH /api/v1/feeds/feed_001/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{"feed_id": "feed_001", "collection_id": "col_1", "settings": body})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func TestFeedAddSendsSettings(t *testing.T) {
	srv, rec := startFeedSettingsServer(t)
	out, err := executeCommand("feed", "add", "https://example.com/feed.xml",
		"--pipeline", "text.short", "--language", "fr-CA", "--server", srv.URL)
	if err != nil {
		t.Fatalf("feed add: %v", err)
	}
	if !strings.Contains(out, "Feed ID: feed_new123") {
		t.Errorf("output = %q", out)
	}
	sent := rec.sent("POST /api/v1/feeds")
	if len(sent) != 1 {
		t.Fatalf("%d creates sent", len(sent))
	}
	got, _ := sent[0]["settings"].(map[string]any)
	if got["pipeline"] != "text.short" || got["language"] != "fr-CA" || len(got) != 2 {
		t.Fatalf("settings = %v", got)
	}
}

func TestFeedAddWithoutSettingsFlagsSendsNoSettings(t *testing.T) {
	srv, rec := startFeedSettingsServer(t)
	if _, err := executeCommand("feed", "add", "https://example.com/feed.xml", "--server", srv.URL); err != nil {
		t.Fatalf("feed add: %v", err)
	}
	sent := rec.sent("POST /api/v1/feeds")
	if len(sent) != 1 {
		t.Fatalf("%d creates sent", len(sent))
	}
	if _, ok := sent[0]["settings"]; ok {
		t.Errorf("settings should be absent when no setting flags given: %v", sent[0])
	}
}

func TestFeedSetPatchesOnlyGivenFlags(t *testing.T) {
	srv, rec := startFeedSettingsServer(t)
	out, err := executeCommand("feed", "set", "https://example.com/feed.xml", "--language", "de", "--server", srv.URL)
	if err != nil {
		t.Fatalf("feed set: %v", err)
	}
	if !strings.Contains(out, "feed_001") {
		t.Errorf("output = %q", out)
	}
	sent := rec.sent("PATCH /api/v1/feeds/feed_001/settings")
	if len(sent) != 1 || sent[0]["language"] != "de" || len(sent[0]) != 1 {
		t.Fatalf("patch = %v", sent)
	}
}

func TestFeedSetClearWithEmptyString(t *testing.T) {
	srv, rec := startFeedSettingsServer(t)
	if _, err := executeCommand("feed", "set", "feed_001", "--pipeline", "", "--server", srv.URL); err != nil {
		t.Fatalf("feed set clear: %v", err)
	}
	sent := rec.sent("PATCH /api/v1/feeds/feed_001/settings")
	if len(sent) != 1 || sent[0]["pipeline"] != "" || len(sent[0]) != 1 {
		t.Fatalf("clear patch = %v", sent)
	}
}

func TestFeedSetRequiresAtLeastOneFlag(t *testing.T) {
	_, err := executeCommand("feed", "set", "feed_001")
	if err == nil {
		t.Fatal("expected usage error")
	}
	var outErr *output.Error
	if !errors.As(err, &outErr) || outErr.ExitCode != output.ExitUsage {
		t.Errorf("err = %T %v, want usage error", err, err)
	}
}
