package steps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

// YouTubeSourceKey returns the canonical case-preserving source_key for a
// YouTube video: "youtube:<videoID>". Returns "" when videoID is blank.
func YouTubeSourceKey(videoID string) string {
	return youtube.VideoSourceKey(videoID)
}

// YouTubeGUID returns the canonical case-preserving feed GUID for a YouTube
// video: "yt:video:<videoID>". Returns "" when videoID is blank.
func YouTubeGUID(videoID string) string {
	return youtube.VideoGUID(videoID)
}

// RSSSourceKey returns the canonical case-preserving source_key for an RSS or
// Atom feed item: "rss:<first-32-hex-sha256(feedURL + "\n" + guid)>".
// Returns "" when either feedURL or guid is blank.
func RSSSourceKey(feedURL, guid string) string {
	feedURL = strings.TrimSpace(feedURL)
	guid = strings.TrimSpace(guid)
	if feedURL == "" || guid == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(feedURL + "\n" + guid))
	return "rss:" + hex.EncodeToString(sum[:])[:32]
}

// RSSURLSourceKey returns the deterministic fallback source_key for a one-off
// RSS/podcast audio episode URL: "rss:<first-32-hex-sha256(url)>".
// Returns "" when rawURL is blank.
func RSSURLSourceKey(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(rawURL))
	return "rss:" + hex.EncodeToString(sum[:])[:32]
}

// ItemDeduplicator filters out feed items already seen by GUID in FeedItemStore
// or already ingested under their canonical source_key in the feed's profile.
// Known objects matched by source_key are linked into feed_items and the feed's
// collection_items without enqueueing a duplicate child job.
type ItemDeduplicator struct {
	pipeline.BaseContract
	store       storage.FeedItemStore
	objects     storage.ObjectStore
	collections storage.CollectionStore
}

// ItemDeduplicatorOption configures optional stores on an ItemDeduplicator.
type ItemDeduplicatorOption func(*ItemDeduplicator)

// WithDeduplicatorObjects configures profile-scoped source_key pre-dedup
// against the object store.
func WithDeduplicatorObjects(objects storage.ObjectStore) ItemDeduplicatorOption {
	return func(d *ItemDeduplicator) { d.objects = objects }
}

// WithDeduplicatorCollections configures collection membership linking for
// items matched by source_key pre-dedup.
func WithDeduplicatorCollections(collections storage.CollectionStore) ItemDeduplicatorOption {
	return func(d *ItemDeduplicator) { d.collections = collections }
}

// NewItemDeduplicator creates an ItemDeduplicator. Pass nil for stub/passthrough mode.
func NewItemDeduplicator(store storage.FeedItemStore, opts ...ItemDeduplicatorOption) *ItemDeduplicator {
	d := &ItemDeduplicator{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires: []string{"Metadata"},
			Produces: []string{"Metadata"},
		}),
		store: store,
	}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

func (s *ItemDeduplicator) Name() string { return "item_deduplicator" }

func (s *ItemDeduplicator) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	rawItems, ok := draft.Metadata["feed_items"]
	if !ok {
		draft.Metadata["feed_items_new"] = []map[string]any{}
		return draft, nil
	}

	items, ok := rawItems.([]map[string]any)
	if !ok {
		return nil, fmt.Errorf("item_deduplicator: feed_items has unexpected type %T", rawItems)
	}

	feedURL, _ := draft.Metadata["feed_url"].(string)
	for _, item := range items {
		ensureItemSourceKey(item, feedURL)
	}

	// In stub mode (no stores), pass all items through with canonical source_key set.
	if s.store == nil && s.objects == nil {
		draft.Metadata["feed_items_new"] = items
		return draft, nil
	}

	feedID := feedIDFromMetadata(draft.Metadata)
	collectionID, err := s.resolveCollectionID(ctx, draft.Metadata, feedID)
	if err != nil {
		return nil, err
	}

	newItems := make([]map[string]any, 0, len(items))
	var knownItems []map[string]any
	for _, item := range items {
		guid, _ := item["guid"].(string)

		if s.store != nil && guid != "" {
			exists, err := s.store.ExistsByGUID(ctx, feedID, guid)
			if err != nil {
				return nil, fmt.Errorf("item_deduplicator: check guid %q: %w", guid, err)
			}
			if exists {
				continue
			}
		}

		matched, err := s.dedupBySourceKey(ctx, feedID, collectionID, draft.ProfileID, item)
		if err != nil {
			return nil, err
		}
		if matched {
			knownItems = append(knownItems, item)
			continue
		}

		newItems = append(newItems, item)
	}

	draft.Metadata["feed_items_new"] = newItems
	if len(knownItems) > 0 {
		draft.Metadata["feed_items_known"] = knownItems
	}
	return draft, nil
}

func (s *ItemDeduplicator) resolveCollectionID(ctx context.Context, md map[string]any, feedID string) (string, error) {
	collectionID := collectionSetting(md, storageutil.CollectionIDKey)
	if collectionID != "" || s.collections == nil || feedID == "" {
		return collectionID, nil
	}
	col, err := s.collections.GetByFeed(ctx, feedID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return "", nil
		}
		return "", fmt.Errorf("item_deduplicator: lookup feed collection %q: %w", feedID, err)
	}
	if col != nil {
		return col.ID, nil
	}
	return "", nil
}

// dedupBySourceKey checks whether item's source_key (or one-off episode URL
// fallback source_key) already exists in profileID. When found, it links the
// existing object into feed_items and collection_items, annotates
// item["existing_object_id"], and reports matched=true.
func (s *ItemDeduplicator) dedupBySourceKey(ctx context.Context, feedID, collectionID, profileID string, item map[string]any) (bool, error) {
	if s.objects == nil {
		return false, nil
	}
	keys := candidateSourceKeys(item)
	for _, key := range keys {
		existing, err := s.objects.GetBySourceKey(ctx, key, profileID)
		if err != nil && !errors.Is(err, storage.ErrNotFound) {
			return false, fmt.Errorf("item_deduplicator: check source_key %q: %w", key, err)
		}
		if existing == nil {
			continue
		}
		if err := s.linkExisting(ctx, feedID, collectionID, item, existing.ID); err != nil {
			return false, err
		}
		item["existing_object_id"] = existing.ID
		return true, nil
	}
	return false, nil
}

func candidateSourceKeys(item map[string]any) []string {
	var keys []string
	add := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		for _, prev := range keys {
			if prev == k {
				return
			}
		}
		keys = append(keys, k)
	}
	if sk, _ := item["source_key"].(string); sk != "" {
		add(sk)
	}
	if encURL, _ := item["enclosure_url"].(string); encURL != "" {
		add(RSSURLSourceKey(encURL))
	}
	if link, _ := item["link"].(string); link != "" {
		add(RSSURLSourceKey(link))
	}
	return keys
}

// linkExisting records feed_items and collection_items rows for an item whose
// object already exists in the profile, so no duplicate child job is enqueued.
func (s *ItemDeduplicator) linkExisting(ctx context.Context, feedID, collectionID string, item map[string]any, objectID string) error {
	guid, _ := item["guid"].(string)
	link, _ := item["link"].(string)
	sourceKey, _ := item["source_key"].(string)

	if s.store != nil && feedID != "" && guid != "" {
		exists, err := s.store.ExistsByGUID(ctx, feedID, guid)
		if err != nil {
			return fmt.Errorf("item_deduplicator: check feed_item %q: %w", guid, err)
		}
		if !exists {
			fi := &storage.FeedItem{
				ID:       uuid.New().String(),
				FeedID:   feedID,
				GUID:     guid,
				Link:     link,
				ObjectID: objectID,
			}
			if err := s.store.Create(ctx, fi); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
				return fmt.Errorf("item_deduplicator: record feed_item %q: %w", guid, err)
			}
		}
	}

	if s.collections != nil && collectionID != "" {
		itemKey := firstNonEmpty(guid, sourceKey)
		if itemKey != "" {
			_, err := s.collections.AddItem(ctx, &storage.CollectionItem{
				CollectionID: collectionID,
				ObjectID:     objectID,
				ItemKey:      itemKey,
				Home:         true,
			})
			if err != nil {
				return fmt.Errorf("item_deduplicator: link collection item %q: %w", itemKey, err)
			}
		}
	}
	return nil
}

// ensureItemSourceKey sets item["source_key"] when absent: YouTube items
// receive the case-preserving "youtube:<id>" key, while other feed items
// receive the canonical RSS key when both feedURL and item["guid"] are
// present. An existing non-empty source_key is always preserved verbatim.
func ensureItemSourceKey(item map[string]any, feedURL string) string {
	if existing, _ := item["source_key"].(string); strings.TrimSpace(existing) != "" {
		return existing
	}
	if videoID, _ := item["video_id"].(string); strings.TrimSpace(videoID) != "" {
		key := YouTubeSourceKey(videoID)
		item["source_key"] = key
		return key
	}
	guid, _ := item["guid"].(string)
	if strings.HasPrefix(strings.TrimSpace(guid), youtube.VideoGUIDPrefix) {
		if key := YouTubeSourceKey(guid); key != "" {
			item["source_key"] = key
			return key
		}
	}
	if key := RSSSourceKey(feedURL, guid); key != "" {
		item["source_key"] = key
		return key
	}
	return ""
}

func feedIDFromMetadata(md map[string]any) string {
	if md == nil {
		return ""
	}
	if id, _ := md["feed_id"].(string); strings.TrimSpace(id) != "" {
		return strings.TrimSpace(id)
	}
	return collectionSetting(md, storageutil.CollectionFeedIDKey)
}
