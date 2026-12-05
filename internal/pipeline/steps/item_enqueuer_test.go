package steps

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestItemEnqueuerCreatesSection(t *testing.T) {
	items := []map[string]any{
		{"guid": "g1", "title": "First", "link": "https://example.com/1", "content": "Body one"},
		{"guid": "g2", "title": "Second", "link": "https://example.com/2", "content": ""},
	}
	step := NewItemEnqueuer()
	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{"feed_items_new": items},
	}
	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(got.Sections) != 2 {
		t.Fatalf("expected 2 sections, got %d", len(got.Sections))
	}
	if got.Sections[0].Title != "First" {
		t.Errorf("section[0].Title: got %q", got.Sections[0].Title)
	}
	pending, ok := got.Metadata["items_to_enqueue"].([]map[string]any)
	if !ok || len(pending) != 2 {
		t.Errorf("items_to_enqueue: got %T len=%d", got.Metadata["items_to_enqueue"], len(pending))
	}
}

func TestItemEnqueuerNoItems(t *testing.T) {
	step := NewItemEnqueuer()
	draft := &storage.KnowledgeObject{}
	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	pending, ok := got.Metadata["items_to_enqueue"].([]map[string]any)
	if !ok || len(pending) != 0 {
		t.Errorf("expected empty items_to_enqueue")
	}
}

func TestItemEnqueuerLinkFallback(t *testing.T) {
	items := []map[string]any{
		{"guid": "g1", "title": "T", "link": "https://example.com/1", "content": ""},
	}
	step := NewItemEnqueuer()
	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{"feed_items_new": items},
	}
	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.Sections[0].Content != "https://example.com/1" {
		t.Errorf("expected link as content fallback, got %q", got.Sections[0].Content)
	}
}

func collectionData(pipeline, language string) map[string]any {
	col := map[string]any{}
	if pipeline != "" {
		col["pipeline"] = pipeline
	}
	if language != "" {
		col["language"] = language
	}
	return map[string]any{"collection": col}
}

func TestItemEnqueuerAppliesCollectionOverrides(t *testing.T) {
	items := []map[string]any{
		{"guid": "g1", "title": "One", "link": "https://example.com/1", "content": "Body one"},
		{"guid": "g2", "title": "Two", "link": "https://example.com/2", "content": ""},
	}
	draft := &storage.KnowledgeObject{Metadata: map[string]any{
		"feed_items_new": items,
		"data":           collectionData("text.short", "fr-CA"),
	}}
	got, err := NewItemEnqueuer().Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
	if len(pending) != 2 {
		t.Fatalf("items_to_enqueue = %d, want 2", len(pending))
	}
	for i, p := range pending {
		if p["pipeline"] != "text.short" {
			t.Errorf("item %d runs %v, want text.short", i, p["pipeline"])
		}
		if p["language"] != "fr-CA" {
			t.Errorf("item %d language = %v, want fr-CA", i, p["language"])
		}
	}
}

func TestItemEnqueuerWithoutOverridesKeepsDefaults(t *testing.T) {
	items := []map[string]any{
		{"guid": "g1", "title": "One", "link": "https://example.com/1", "content": "Body one"},
		{"guid": "g2", "title": "Two", "link": "https://example.com/2", "content": ""},
	}
	for name, md := range map[string]map[string]any{
		"no data":                 {"feed_items_new": items},
		"data without collection": {"feed_items_new": items, "data": map[string]any{"note": "x"}},
		"empty override":          {"feed_items_new": items, "data": collectionData("", "")},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := NewItemEnqueuer().Run(context.Background(), &storage.KnowledgeObject{Metadata: md})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
			if len(pending) != 2 || pending[0]["pipeline"] != "text.long" || pending[1]["pipeline"] != "url.generic" {
				t.Errorf("pipelines = %v, %v; want text.long and url.generic", pending[0]["pipeline"], pending[1]["pipeline"])
			}
			if _, ok := pending[0]["language"]; ok {
				t.Errorf("unexpected language key on item 0: %v", pending[0]["language"])
			}
		})
	}
}

func TestItemEnqueuerRoutesAudioEnclosureToPodcastLocal(t *testing.T) {
	items := []map[string]any{
		{
			"guid":           "ep-101",
			"title":          "Deep Dive",
			"link":           "https://pod.example/episodes/101",
			"content":        "<p>Show notes with links</p>",
			"enclosure_url":  "https://cdn.pod.example/audio/ep101.mp3",
			"enclosure_type": "audio/mpeg",
		},
		{
			"guid":           "ep-102",
			"title":          "Octet Stream M4A",
			"link":           "https://pod.example/episodes/102",
			"content":        "<p>More show notes</p>",
			"enclosure_url":  "https://cdn.pod.example/audio/ep102.m4a",
			"enclosure_type": "application/octet-stream",
		},
	}

	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{
			"feed_id":        "feed_pod1",
			"feed_url":       "https://pod.example/rss.xml",
			"feed_language":  "en-US",
			"feed_items_new": items,
			"data": map[string]any{
				"collection": map[string]any{
					"id":      "col_pod1",
					"feed_id": "feed_pod1",
				},
			},
		},
	}

	got, err := NewItemEnqueuer().Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
	if len(pending) != 2 {
		t.Fatalf("items_to_enqueue = %d, want 2", len(pending))
	}
	for i, p := range pending {
		if p["pipeline"] != "podcast.local" {
			t.Errorf("item %d pipeline = %v, want podcast.local", i, p["pipeline"])
		}
		if p["content"] != items[i]["enclosure_url"] {
			t.Errorf("item %d content = %v, want enclosure_url %v (never show notes)", i, p["content"], items[i]["enclosure_url"])
		}
		if p["show_notes"] != items[i]["content"] {
			t.Errorf("item %d show_notes = %v, want %v", i, p["show_notes"], items[i]["content"])
		}
		if p["collection_id"] != "col_pod1" {
			t.Errorf("item %d collection_id = %v, want col_pod1", i, p["collection_id"])
		}
		if p["language"] != "en-US" {
			t.Errorf("item %d language = %v, want en-US", i, p["language"])
		}
		wantKey := RSSSourceKey("https://pod.example/rss.xml", items[i]["guid"].(string))
		if p["source_key"] != wantKey {
			t.Errorf("item %d source_key = %v, want %q", i, p["source_key"], wantKey)
		}
	}
}

func TestItemEnqueuerCollectionOverrideWinsOverPodcastLocal(t *testing.T) {
	items := []map[string]any{
		{
			"guid":           "ep-200",
			"title":          "Overridden",
			"enclosure_url":  "https://cdn.pod.example/audio/ep200.mp3",
			"enclosure_type": "audio/mpeg",
			"content":        "<p>Notes</p>",
		},
	}
	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{
			"feed_items_new": items,
			"data":           collectionData("custom.audio", "fr"),
		},
	}
	got, err := NewItemEnqueuer().Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
	if len(pending) != 1 || pending[0]["pipeline"] != "custom.audio" || pending[0]["language"] != "fr" {
		t.Fatalf("pending = %v, want pipeline=custom.audio language=fr", pending)
	}
}

func TestItemEnqueuerPreservesYouTubeLinkAndShowNotes(t *testing.T) {
	items := []map[string]any{
		{
			"guid":        "yt:video:AbCdEf12345",
			"video_id":    "AbCdEf12345",
			"channel_id":  "UCSHZKyawb77ixDdsGog4iWA",
			"source_key":  "youtube:AbCdEf12345",
			"title":       "Episode #505",
			"link":        "https://www.youtube.com/watch?v=AbCdEf12345",
			"content":     "",
			"description": "Show notes from media:description",
			"show_notes":  "Show notes from media:description",
			"thumbnail":   "https://i3.ytimg.com/vi/AbCdEf12345/hqdefault.jpg",
			"published":   "2026-11-19T03:15:09+00:00",
		},
	}

	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{
			"feed_id":        "feed_yt1",
			"feed_url":       "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA",
			"feed_items_new": items,
			"data": map[string]any{
				"collection": map[string]any{
					"id":      "col_yt1",
					"feed_id": "feed_yt1",
				},
			},
		},
	}

	got, err := NewItemEnqueuer().Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
	if len(pending) != 1 {
		t.Fatalf("items_to_enqueue = %d, want 1", len(pending))
	}
	p := pending[0]
	if p["pipeline"] != "youtube.captions" {
		t.Errorf("pipeline = %v, want youtube.captions", p["pipeline"])
	}
	if p["content"] != "https://www.youtube.com/watch?v=AbCdEf12345" {
		t.Errorf("content payload = %v, want watch URL", p["content"])
	}
	if p["source_key"] != "youtube:AbCdEf12345" {
		t.Errorf("source_key = %v, want youtube:AbCdEf12345", p["source_key"])
	}
	if p["guid"] != "yt:video:AbCdEf12345" {
		t.Errorf("guid = %v, want yt:video:AbCdEf12345", p["guid"])
	}
	if p["video_id"] != "AbCdEf12345" || p["channel_id"] != "UCSHZKyawb77ixDdsGog4iWA" || p["thumbnail"] != "https://i3.ytimg.com/vi/AbCdEf12345/hqdefault.jpg" {
		t.Errorf("youtube metadata not propagated: %+v", p)
	}
	if p["show_notes"] != "Show notes from media:description" {
		t.Errorf("show_notes = %v", p["show_notes"])
	}
}

func TestItemEnqueuerYouTubeMediumAndCollectionOverride(t *testing.T) {
	t.Run("collection medium youtube routes to youtube.captions", func(t *testing.T) {
		items := []map[string]any{
			{"guid": "entry-1", "title": "Watch Item", "link": "https://www.youtube.com/watch?v=XyZ12345678", "content": ""},
		}
		draft := &storage.KnowledgeObject{
			Metadata: map[string]any{
				"feed_items_new": items,
				"data": map[string]any{
					"collection": map[string]any{
						"id":     "col_yt_med",
						"medium": storage.MediumYouTube,
					},
				},
			},
		}
		got, err := NewItemEnqueuer().Run(context.Background(), draft)
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
		if len(pending) != 1 || pending[0]["pipeline"] != "youtube.captions" {
			t.Fatalf("pending = %+v, want youtube.captions", pending)
		}
	})

	t.Run("collection pipeline override wins over youtube.captions", func(t *testing.T) {
		items := []map[string]any{
			{"guid": "yt:video:AbCdEf12345", "video_id": "AbCdEf12345", "title": "Ep", "link": "https://www.youtube.com/watch?v=AbCdEf12345", "content": ""},
		}
		draft := &storage.KnowledgeObject{
			Metadata: map[string]any{
				"feed_items_new": items,
				"data":           collectionData("url.generic", "fr"),
			},
		}
		got, err := NewItemEnqueuer().Run(context.Background(), draft)
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		pending, _ := got.Metadata["items_to_enqueue"].([]map[string]any)
		if len(pending) != 1 || pending[0]["pipeline"] != "url.generic" || pending[0]["language"] != "fr" {
			t.Fatalf("pending = %+v, want pipeline=url.generic language=fr", pending)
		}
	})
}
