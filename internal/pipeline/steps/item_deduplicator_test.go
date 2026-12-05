package steps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestItemDeduplicatorStubPassthrough(t *testing.T) {
	items := []map[string]any{
		{"guid": "g1", "title": "Item 1"},
		{"guid": "g2", "title": "Item 2"},
	}
	step := NewItemDeduplicator(nil)
	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{"feed_items": items},
	}
	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	newItems, ok := got.Metadata["feed_items_new"].([]map[string]any)
	if !ok {
		t.Fatalf("feed_items_new missing or wrong type")
	}
	if len(newItems) != 2 {
		t.Errorf("expected 2 items, got %d", len(newItems))
	}
}

func TestItemDeduplicatorNoFeedItems(t *testing.T) {
	step := NewItemDeduplicator(nil)
	draft := &storage.KnowledgeObject{}
	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	newItems, ok := got.Metadata["feed_items_new"].([]map[string]any)
	if !ok {
		t.Fatalf("feed_items_new missing or wrong type")
	}
	if len(newItems) != 0 {
		t.Errorf("expected 0 items, got %d", len(newItems))
	}
}

// mockFeedItemStore implements storage.FeedItemStore for testing.
type mockFeedItemStore struct {
	existing map[string]bool // key: "feedID:guid"
}

func (m *mockFeedItemStore) Create(_ context.Context, item *storage.FeedItem) error {
	key := item.FeedID + ":" + item.GUID
	m.existing[key] = true
	return nil
}

func (m *mockFeedItemStore) ExistsByGUID(_ context.Context, feedID, guid string) (bool, error) {
	return m.existing[feedID+":"+guid], nil
}

func TestItemDeduplicatorFiltersExisting(t *testing.T) {
	store := &mockFeedItemStore{
		existing: map[string]bool{"feed-1:g1": true},
	}
	items := []map[string]any{
		{"guid": "g1", "title": "Already seen"},
		{"guid": "g2", "title": "New item"},
	}
	step := NewItemDeduplicator(store)
	draft := &storage.KnowledgeObject{
		Metadata: map[string]any{
			"feed_items": items,
			"feed_id":    "feed-1",
		},
	}
	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	newItems, ok := got.Metadata["feed_items_new"].([]map[string]any)
	if !ok {
		t.Fatalf("feed_items_new wrong type")
	}
	if len(newItems) != 1 {
		t.Errorf("expected 1 new item, got %d", len(newItems))
	}
	if newItems[0]["guid"] != "g2" {
		t.Errorf("expected g2, got %v", newItems[0]["guid"])
	}
}

func TestRSSSourceKeyDeterministicAndCasePreserving(t *testing.T) {
	feedURL := "https://podcast.example/rss.xml"
	guid := "Ep-CaseSensitive-001"
	got := RSSSourceKey(feedURL, guid)
	sum := sha256.Sum256([]byte(feedURL + "\n" + guid))
	want := "rss:" + hex.EncodeToString(sum[:])[:32]
	if got != want {
		t.Fatalf("RSSSourceKey = %q, want %q", got, want)
	}
	if !strings.HasPrefix(got, "rss:") || len(got) != 4+32 {
		t.Errorf("unexpected format: %q", got)
	}
	if RSSSourceKey(feedURL, strings.ToLower(guid)) == got {
		t.Error("RSSSourceKey must preserve GUID case")
	}
	if RSSSourceKey("", guid) != "" || RSSSourceKey(feedURL, "") != "" {
		t.Error("empty feedURL or guid must return empty source key")
	}
}

type mockDedupObjects struct {
	storage.ObjectStore
	byKey map[string]*storage.KnowledgeObject // key: profileID + "\x00" + sourceKey
}

func (m *mockDedupObjects) GetBySourceKey(_ context.Context, key, profileID string) (*storage.KnowledgeObject, error) {
	if obj, ok := m.byKey[profileID+"\x00"+key]; ok {
		return obj, nil
	}
	return nil, nil
}

type mockDedupCollections struct {
	storage.CollectionStore
	byFeed map[string]*storage.Collection
	added  []*storage.CollectionItem
}

func (m *mockDedupCollections) GetByFeed(_ context.Context, feedID string) (*storage.Collection, error) {
	if col, ok := m.byFeed[feedID]; ok {
		return col, nil
	}
	return nil, storage.ErrNotFound
}

func (m *mockDedupCollections) AddItem(_ context.Context, it *storage.CollectionItem) (bool, error) {
	m.added = append(m.added, it)
	return true, nil
}

func TestItemDeduplicatorSourceKeyPreDedupAndLinking(t *testing.T) {
	feedURL := "https://podcast.example/feed.xml"
	knownKey := RSSSourceKey(feedURL, "ep-1")
	preservedKey := "youtube:AbCdEf12345"

	feedItems := &mockFeedItemStore{existing: map[string]bool{}}
	objs := &mockDedupObjects{
		byKey: map[string]*storage.KnowledgeObject{
			"work\x00" + knownKey: {ID: "obj-existing-1", SourceKey: knownKey, ProfileID: "work"},
		},
	}
	cols := &mockDedupCollections{
		byFeed: map[string]*storage.Collection{
			"feed-pod": {ID: "col-pod", FeedID: "feed-pod", ProfileID: "work"},
		},
	}

	step := NewItemDeduplicator(
		feedItems,
		WithDeduplicatorObjects(objs),
		WithDeduplicatorCollections(cols),
	)

	t.Run("same profile links existing object and skips enqueue", func(t *testing.T) {
		draft := &storage.KnowledgeObject{
			ProfileID: "work",
			Metadata: map[string]any{
				"feed_id":  "feed-pod",
				"feed_url": feedURL,
				"feed_items": []map[string]any{
					{"guid": "ep-1", "title": "Known Ep", "link": "https://podcast.example/1"},
					{"guid": "ep-2", "title": "New Ep", "link": "https://podcast.example/2"},
					{"guid": "yt:video:AbCdEf12345", "source_key": preservedKey, "title": "Preserved"},
				},
			},
		}

		got, err := step.Run(context.Background(), draft)
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		newItems, _ := got.Metadata["feed_items_new"].([]map[string]any)
		if len(newItems) != 2 {
			t.Fatalf("expected 2 new items, got %d: %v", len(newItems), newItems)
		}
		if newItems[0]["guid"] != "ep-2" || newItems[0]["source_key"] != RSSSourceKey(feedURL, "ep-2") {
			t.Errorf("newItems[0] = %v", newItems[0])
		}
		if newItems[1]["source_key"] != preservedKey {
			t.Errorf("existing source_key was overwritten: got %v, want %q", newItems[1]["source_key"], preservedKey)
		}

		known, _ := got.Metadata["feed_items_known"].([]map[string]any)
		if len(known) != 1 || known[0]["existing_object_id"] != "obj-existing-1" {
			t.Fatalf("feed_items_known = %v, want 1 entry pointing to obj-existing-1", known)
		}
		if !feedItems.existing["feed-pod:ep-1"] {
			t.Error("expected feed_items row created for known item")
		}
		if len(cols.added) != 1 {
			t.Fatalf("expected 1 collection_items link, got %d", len(cols.added))
		}
		ci := cols.added[0]
		if ci.CollectionID != "col-pod" || ci.ObjectID != "obj-existing-1" || ci.ItemKey != "ep-1" || !ci.Home {
			t.Errorf("collection item = %+v", ci)
		}
	})

	t.Run("different profile does not match existing object", func(t *testing.T) {
		draft := &storage.KnowledgeObject{
			ProfileID: "personal",
			Metadata: map[string]any{
				"feed_id":  "feed-other",
				"feed_url": feedURL,
				storageutil.MetadataDataKey: map[string]any{
					storageutil.CollectionDataKey: map[string]any{
						storageutil.CollectionIDKey: "col-other",
					},
				},
				"feed_items": []map[string]any{
					{"guid": "ep-1", "title": "Same GUID Other Profile"},
				},
			},
		}
		got, err := step.Run(context.Background(), draft)
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		newItems, _ := got.Metadata["feed_items_new"].([]map[string]any)
		if len(newItems) != 1 {
			t.Fatalf("expected 1 new item in different profile, got %d", len(newItems))
		}
	})
}

func TestYouTubeIdentityCaseSensitivityNoCollision(t *testing.T) {
	mixedID := "AbCdEf12345"
	lowerID := "abcdef12345"

	mixedKey := YouTubeSourceKey(mixedID)
	lowerKey := YouTubeSourceKey(lowerID)
	mixedGUID := YouTubeGUID(mixedID)
	lowerGUID := YouTubeGUID(lowerID)

	if mixedKey != "youtube:AbCdEf12345" || lowerKey != "youtube:abcdef12345" {
		t.Fatalf("keys = %q / %q", mixedKey, lowerKey)
	}
	if mixedGUID != "yt:video:AbCdEf12345" || lowerGUID != "yt:video:abcdef12345" {
		t.Fatalf("guids = %q / %q", mixedGUID, lowerGUID)
	}
	if mixedKey == lowerKey || mixedGUID == lowerGUID {
		t.Fatal("YouTube identity helpers must not lowercase IDs")
	}

	feedItems := &mockFeedItemStore{existing: map[string]bool{}}
	objs := &mockDedupObjects{
		byKey: map[string]*storage.KnowledgeObject{
			"research\x00" + mixedKey: {ID: "obj-yt-mixed", SourceKey: mixedKey, ProfileID: "research"},
		},
	}
	cols := &mockDedupCollections{
		byFeed: map[string]*storage.Collection{
			"feed-yt": {ID: "col-yt", FeedID: "feed-yt", ProfileID: "research"},
		},
	}

	step := NewItemDeduplicator(
		feedItems,
		WithDeduplicatorObjects(objs),
		WithDeduplicatorCollections(cols),
	)

	draft := &storage.KnowledgeObject{
		ProfileID: "research",
		Metadata: map[string]any{
			"feed_id":  "feed-yt",
			"feed_url": "https://www.youtube.com/feeds/videos.xml?channel_id=UCtest",
			"feed_items": []map[string]any{
				{
					"guid":       mixedGUID,
					"video_id":   mixedID,
					"source_key": mixedKey,
					"title":      "Mixed Case Video",
					"link":       "https://www.youtube.com/watch?v=" + mixedID,
				},
				{
					"guid":     lowerGUID,
					"video_id": lowerID,
					"title":    "Lower Case Video",
					"link":     "https://www.youtube.com/watch?v=" + lowerID,
				},
			},
		},
	}

	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	// Only mixedID was already ingested; lowerID must NOT collide with it.
	newItems, _ := got.Metadata["feed_items_new"].([]map[string]any)
	if len(newItems) != 1 {
		t.Fatalf("len(feed_items_new) = %d, want 1: %v", len(newItems), newItems)
	}
	if newItems[0]["guid"] != lowerGUID || newItems[0]["source_key"] != lowerKey {
		t.Errorf("newItems[0] = %v, want guid=%q source_key=%q", newItems[0], lowerGUID, lowerKey)
	}

	known, _ := got.Metadata["feed_items_known"].([]map[string]any)
	if len(known) != 1 || known[0]["existing_object_id"] != "obj-yt-mixed" {
		t.Fatalf("feed_items_known = %v, want 1 match for obj-yt-mixed", known)
	}
	if !feedItems.existing["feed-yt:"+mixedGUID] {
		t.Error("expected feed_items link for mixed-case existing video")
	}
	if feedItems.existing["feed-yt:"+lowerGUID] {
		t.Error("lower-case video must not have been linked as existing")
	}
	if len(cols.added) != 1 || cols.added[0].ItemKey != mixedGUID || cols.added[0].ObjectID != "obj-yt-mixed" {
		t.Errorf("collection_items added = %+v", cols.added)
	}
}
