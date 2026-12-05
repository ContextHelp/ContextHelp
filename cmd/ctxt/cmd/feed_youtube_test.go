package cmd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"
)

func TestFeedAddBackfillSendsParamAndPrintsSummary(t *testing.T) {
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/feeds" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":  "feed_yt123",
			"url": "https://www.youtube.com/feeds/videos.xml?channel_id=UC1",
			"backfill": map[string]any{
				"total":        5,
				"enqueued":     3,
				"deduplicated": 2,
			},
		})
	}))
	defer srv.Close()

	out, err := executeCommand("feed", "add", "https://www.youtube.com/@example", "--backfill", "5", "--server", srv.URL)
	if err != nil {
		t.Fatalf("feed add --backfill: %v", err)
	}
	if sent["backfill"] != float64(5) {
		t.Fatalf("request backfill = %v, want 5", sent["backfill"])
	}
	if !strings.Contains(out, "Feed ID: feed_yt123") {
		t.Errorf("output missing feed ID: %q", out)
	}
	if !strings.Contains(out, "Backfill: 3 enqueued, 2 deduplicated (5 total)") {
		t.Errorf("output missing backfill summary: %q", out)
	}
}

func TestFeedAddRejectsNegativeBackfill(t *testing.T) {
	_, err := executeCommand("feed", "add", "https://www.youtube.com/@example", "--backfill", "-2")
	if err == nil {
		t.Fatal("expected usage error for negative --backfill")
	}
	var outErr *output.Error
	if !errors.As(err, &outErr) || outErr.ExitCode != output.ExitUsage {
		t.Errorf("err = %T %v, want usage error", err, err)
	}
}

func TestFeedAddWithoutBackfillOmitsBackfillField(t *testing.T) {
	srv, rec := startFeedSettingsServer(t)
	if _, err := executeCommand("feed", "add", "https://example.com/feed.xml", "--server", srv.URL); err != nil {
		t.Fatalf("feed add: %v", err)
	}
	sent := rec.sent("POST /api/v1/feeds")
	if len(sent) != 1 {
		t.Fatalf("%d creates sent", len(sent))
	}
	if _, ok := sent[0]["backfill"]; ok {
		t.Errorf("backfill should be omitted when zero: %v", sent[0])
	}
}
