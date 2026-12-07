package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestFeedAddAndSyncEpisodesDryRunCLI(t *testing.T) {
	var addBody map[string]any
	var syncBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/feeds":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &addBody)
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(dpkmsclient.FeedCreateResult{
				DryRun:          true,
				TotalCandidates: 4,
				DateLookups:     2,
				Matched: []dpkmsclient.EpisodeMatch{
					{Title: "Deep Sleep", Published: "2025-05-12T00:00:00Z", SourceKey: "youtube:Vid00000001"},
				},
				TranscriptUnavailable: true,
				Note:                  "Transcript text is not yet stored for uningested episodes.",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/feeds/feed_ep01/sync":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &syncBody)
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(dpkmsclient.FeedSyncResult{
				DryRun:          true,
				EpisodesSpec:    "-2",
				TotalCandidates: 5,
				Matched: []dpkmsclient.EpisodeMatch{
					{Title: "Ep 5", SourceKey: "rss:abc123"},
					{Title: "Ep 4", SourceKey: "rss:def456"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	out, err := executeCommand("feed", "add", "https://www.youtube.com/@example", "--episodes", `"sleep"`, "--dry-run", "--server", srv.URL)
	if err != nil {
		t.Fatalf("feed add --episodes --dry-run: %v", err)
	}
	if addBody["episodes"] != `"sleep"` || addBody["dry_run"] != true {
		t.Fatalf("unexpected feed add payload: %v", addBody)
	}
	if !strings.Contains(out, "Dry run: 1 matched of 4") || !strings.Contains(out, "Date lookups: 2") || !strings.Contains(out, "Transcript text is not yet stored") {
		t.Errorf("unexpected dry-run output:\n%s", out)
	}

	out, err = executeCommand("feed", "sync", "feed_ep01", "--episodes=-2", "--dry-run", "--server", srv.URL)
	if err != nil {
		t.Fatalf("feed sync --episodes --dry-run: %v", err)
	}
	if syncBody["episodes"] != "-2" || syncBody["dry_run"] != true {
		t.Fatalf("unexpected feed sync payload: %v", syncBody)
	}
	if !strings.Contains(out, "Dry run: 2 matched of 5") || !strings.Contains(out, "Ep 5") {
		t.Errorf("unexpected sync dry-run output:\n%s", out)
	}
}

func TestCollectionAddNameResolutionAndURLCaptureCLI(t *testing.T) {
	cols := []*storage.Collection{
		{ID: "col_sleep", Kind: storage.CollectionKindSelection, Name: "Sleep-Notes", Medium: storage.MediumYouTube},
		{ID: "col_focus1", Kind: storage.CollectionKindSelection, Name: "Focus Alpha", Medium: storage.MediumPodcast},
		{ID: "col_focus2", Kind: storage.CollectionKindSelection, Name: "Focus Beta", Medium: storage.MediumPodcast},
	}

	var analyzePayloads []map[string]any
	var itemAdds []dpkmsclient.CollectionItemAdd
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/collections":
			_ = json.NewEncoder(w).Encode(map[string]any{"collections": cols, "total": len(cols)})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/analyze":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			analyzePayloads = append(analyzePayloads, body)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(dpkmsclient.AnalyzeResult{JobID: "job_cap_01"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/collections/col_sleep/items":
			var body dpkmsclient.CollectionItemAdd
			_ = json.NewDecoder(r.Body).Decode(&body)
			itemAdds = append(itemAdds, body)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(dpkmsclient.CollectionItemAddResult{
				Item:  &storage.CollectionItem{CollectionID: "col_sleep", ObjectID: body.ObjectID, ItemKey: body.ObjectID},
				Added: true,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origInteractive := collectionInteractive
	t.Cleanup(func() { collectionInteractive = origInteractive })

	t.Run("folded name matches and supports mixed URL + object IDs", func(t *testing.T) {
		collectionInteractive = func() bool { return false }
		out, err := executeCommand("collection", "add", "sleep_notes", "https://youtu.be/AbCdEf12345", "obj_42", "--server", srv.URL)
		if err != nil {
			t.Fatalf("collection add folded name: %v", err)
		}
		if len(analyzePayloads) != 1 || analyzePayloads[0]["collection"] != "col_sleep" || analyzePayloads[0]["content"] != "https://youtu.be/AbCdEf12345" {
			t.Fatalf("unexpected analyze payloads: %+v", analyzePayloads)
		}
		if len(itemAdds) != 1 || itemAdds[0].ObjectID != "obj_42" {
			t.Fatalf("unexpected item adds: %+v", itemAdds)
		}
		if !strings.Contains(out, "job_cap_01") || !strings.Contains(out, "Added obj_42") {
			t.Errorf("unexpected output:\n%s", out)
		}
	})

	t.Run("non-TTY refuses single close match naming suggestion", func(t *testing.T) {
		collectionInteractive = func() bool { return false }
		_, err := executeCommand("collection", "add", "slep-notes", "obj_42", "--server", srv.URL)
		if err == nil {
			t.Fatal("expected refusal in non-TTY mode")
		}
		if !strings.Contains(err.Error(), "Sleep-Notes") || !strings.Contains(err.Error(), "col_sleep") {
			t.Errorf("expected suggestion in error, got: %v", err)
		}
	})

	t.Run("TTY prompts and confirms single close match", func(t *testing.T) {
		collectionInteractive = func() bool { return true }
		rootCmd.SetIn(bytes.NewBufferString("y\n"))
		t.Cleanup(func() { rootCmd.SetIn(nil) })

		analyzeBefore := len(analyzePayloads)
		out, err := executeCommand("capture", "https://youtu.be/AbCdEf12345", "--collection", "slep-notes", "--server", srv.URL)
		if err != nil {
			t.Fatalf("capture --collection TTY confirm: %v", err)
		}
		if len(analyzePayloads) != analyzeBefore+1 || analyzePayloads[len(analyzePayloads)-1]["collection"] != "col_sleep" {
			t.Fatalf("expected confirmed collection col_sleep in analyze payload: %+v", analyzePayloads)
		}
		_ = out
	})

	t.Run("multiple close matches lists all and refuses", func(t *testing.T) {
		collectionInteractive = func() bool { return true }
		_, err := executeCommand("collection", "add", "focus", "obj_42", "--server", srv.URL)
		if err == nil {
			t.Fatal("expected refusal on ambiguous collection match")
		}
		if !strings.Contains(err.Error(), "Focus Alpha") || !strings.Contains(err.Error(), "Focus Beta") {
			t.Errorf("expected both candidates in error, got: %v", err)
		}
	})
}
