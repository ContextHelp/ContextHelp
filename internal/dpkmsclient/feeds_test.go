package dpkmsclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestCreateFeedClient(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/feeds" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "feed_yt001",
			"url":    "https://www.youtube.com/feeds/videos.xml?channel_id=UC1",
			"format": "atom",
			"status": "active",
			"collection": map[string]any{
				"id":      "col_yt001",
				"medium":  storage.MediumYouTube,
				"feed_id": "feed_yt001",
			},
			"backfill": map[string]any{
				"total":        5,
				"enqueued":     4,
				"deduplicated": 1,
				"job_ids":      []string{"job-1"},
			},
		})
	}))
	defer srv.Close()

	c, err := New(Endpoint{URL: srv.URL})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res, err := c.CreateFeed(context.Background(), FeedCreate{
		URL:      "https://www.youtube.com/channel/UC1",
		Profile:  "research",
		Settings: &storage.CollectionSettings{Language: "en-US"},
		Backfill: 5,
	})
	if err != nil {
		t.Fatalf("CreateFeed: %v", err)
	}
	if gotBody["backfill"] != float64(5) {
		t.Errorf("request backfill = %v, want 5", gotBody["backfill"])
	}
	if res.Feed == nil || res.ID != "feed_yt001" {
		t.Fatalf("feed = %+v", res.Feed)
	}
	if res.Collection == nil || res.Collection.Medium != storage.MediumYouTube {
		t.Fatalf("collection = %+v", res.Collection)
	}
	if res.Backfill == nil || res.Backfill.Total != 5 || res.Backfill.Enqueued != 4 || res.Backfill.Deduplicated != 1 {
		t.Fatalf("backfill = %+v", res.Backfill)
	}
}
