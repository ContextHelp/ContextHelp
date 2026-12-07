package jobs

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// linkFeedMembership records feed_items and collection_items rows for a
// persisted object created or matched by a fanned-out feed item job. Both
// writes are idempotent: existing feed_items rows are skipped and AddItem
// returns (false, nil) when the same (collection_id, item_key, object_id) is
// already linked.
func (p *WorkerPool) linkFeedMembership(ctx context.Context, job *storage.Job, objectID string) {
	if p.store == nil || job == nil || objectID == "" || len(job.UserData) == 0 || job.Pipeline == "feed.sync" {
		return
	}
	colData, _ := job.UserData[storageutil.CollectionDataKey].(map[string]any)
	fiData, _ := job.UserData[storageutil.FeedItemDataKey].(map[string]any)
	if colData == nil && fiData == nil {
		return
	}

	collectionID := firstNonEmptyStr(mapString(colData, storageutil.CollectionIDKey))
	feedID := firstNonEmptyStr(
		mapString(fiData, "feed_id"),
		mapString(colData, storageutil.CollectionFeedIDKey),
	)
	guid := firstNonEmptyStr(
		mapString(fiData, "guid"),
		mapString(colData, storageutil.CollectionItemKey),
	)
	link := mapString(fiData, "link")
	itemKey := firstNonEmptyStr(
		mapString(colData, storageutil.CollectionItemKey),
		guid,
		job.UserSourceKey,
		objectID,
	)
	home := true
	if colData != nil {
		if h, ok := colData[storageutil.CollectionHomeKey].(bool); ok {
			home = h
		}
	}

	p.recordFeedAndCollection(ctx, feedID, collectionID, guid, itemKey, link, objectID, home)
}

// syncFeedCollectionLanguage persists a feed's declared <language> (from
// feed_parser's feed_language metadata) into its feed collection's
// settings.language when the collection does not already carry an explicit
// language override.
func (p *WorkerPool) syncFeedCollectionLanguage(ctx context.Context, job *storage.Job, draft *storage.KnowledgeObject) {
	if p.store == nil || p.store.Collections() == nil || job == nil || draft == nil || job.Pipeline != "feed.sync" {
		return
	}
	rawLang := mapString(draft.Metadata, "feed_language")
	if rawLang == "" {
		return
	}
	lang := strings.ReplaceAll(rawLang, "_", "-")
	if err := (storage.CollectionSettings{Language: lang}).Validate(); err != nil {
		return
	}

	colData, _ := job.UserData[storageutil.CollectionDataKey].(map[string]any)
	colID := mapString(colData, storageutil.CollectionIDKey)
	feedID := mapString(colData, storageutil.CollectionFeedIDKey)
	if feedID == "" {
		feedID = strings.TrimPrefix(job.Source, "feed:")
		if feedID == job.Source {
			feedID = ""
		}
	}

	var (
		col *storage.Collection
		err error
	)
	if colID != "" {
		col, err = p.store.Collections().Get(ctx, colID)
	} else if feedID != "" {
		col, err = p.store.Collections().GetByFeed(ctx, feedID)
	}
	if err != nil || col == nil || col.Settings.Language != "" {
		return
	}
	if _, err := p.store.Collections().PatchSettings(ctx, col.ID, storage.CollectionSettingsPatch{Language: &lang}); err != nil {
		slog.Warn("jobs: persist feed language on collection", "collection", col.ID, "language", lang, "err", err)
	}
}

func (p *WorkerPool) recordFeedAndCollection(ctx context.Context, feedID, collectionID, guid, itemKey, link, objectID string, home bool) {
	if p.store == nil || objectID == "" {
		return
	}
	if feedID != "" && guid != "" {
		exists, err := p.store.FeedItems().ExistsByGUID(ctx, feedID, guid)
		if err != nil {
			slog.Warn("jobs: check feed item", "feed", feedID, "guid", guid, "err", err)
		} else if !exists {
			fi := &storage.FeedItem{
				ID:       uuid.New().String(),
				FeedID:   feedID,
				GUID:     guid,
				Link:     link,
				ObjectID: objectID,
			}
			if err := p.store.FeedItems().Create(ctx, fi); err != nil && !errors.Is(err, storage.ErrAlreadyExists) {
				slog.Warn("jobs: record feed item", "feed", feedID, "guid", guid, "object", objectID, "err", err)
			}
		}
	}

	if collectionID == "" && feedID != "" {
		col, err := p.store.Collections().GetByFeed(ctx, feedID)
		if err == nil && col != nil {
			collectionID = col.ID
		} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
			slog.Warn("jobs: lookup feed collection", "feed", feedID, "err", err)
		}
	}

	if collectionID != "" && itemKey != "" {
		_, err := p.store.Collections().AddItem(ctx, &storage.CollectionItem{
			CollectionID: collectionID,
			ObjectID:     objectID,
			ItemKey:      itemKey,
			Home:         home,
		})
		if err != nil {
			slog.Warn("jobs: link collection item", "collection", collectionID, "item_key", itemKey, "object", objectID, "err", err)
		}
	}
}

// buildFanOutItemUserData constructs the child job's UserData from a staged
// fan-out item. Returns nil when no collection, feed, or enclosure metadata is
// carried so bare container jobs keep empty UserData.
func buildFanOutItemUserData(item map[string]any) map[string]any {
	collectionID := mapString(item, "collection_id")
	lang := mapString(item, "language")
	feedID := mapString(item, "feed_id")
	feedURL := mapString(item, "feed_url")
	guid := mapString(item, "guid")
	link := mapString(item, "link")
	sourceKey := mapString(item, "source_key")
	enclosureURL := mapString(item, "enclosure_url")
	enclosureType := mapString(item, "enclosure_type")
	showNotes := mapString(item, "show_notes")
	title := mapString(item, "title")
	published := mapString(item, "published")
	videoID := mapString(item, "video_id")
	channelID := mapString(item, "channel_id")
	thumbnail := mapString(item, "thumbnail")

	if collectionID == "" && lang == "" && feedID == "" && enclosureURL == "" && videoID == "" {
		return nil
	}

	userData := map[string]any{}
	if collectionID != "" || lang != "" || feedID != "" {
		colMap := map[string]any{}
		setStrIfNonEmpty(colMap, storageutil.CollectionIDKey, collectionID)
		setStrIfNonEmpty(colMap, storageutil.CollectionLanguageKey, lang)
		setStrIfNonEmpty(colMap, storageutil.CollectionFeedIDKey, feedID)
		if collectionID != "" || feedID != "" {
			setStrIfNonEmpty(colMap, storageutil.CollectionItemKey, firstNonEmptyStr(guid, sourceKey))
		}
		if len(colMap) > 0 {
			userData[storageutil.CollectionDataKey] = colMap
		}
	}

	if feedID != "" || enclosureURL != "" || collectionID != "" || videoID != "" {
		fiMap := map[string]any{}
		setStrIfNonEmpty(fiMap, "feed_id", feedID)
		setStrIfNonEmpty(fiMap, "feed_url", feedURL)
		setStrIfNonEmpty(fiMap, "guid", guid)
		setStrIfNonEmpty(fiMap, "link", link)
		setStrIfNonEmpty(fiMap, "enclosure_url", enclosureURL)
		setStrIfNonEmpty(fiMap, "enclosure_type", enclosureType)
		setStrIfNonEmpty(fiMap, "show_notes", showNotes)
		setStrIfNonEmpty(fiMap, "title", title)
		setStrIfNonEmpty(fiMap, "published", published)
		setStrIfNonEmpty(fiMap, "video_id", videoID)
		setStrIfNonEmpty(fiMap, "channel_id", channelID)
		setStrIfNonEmpty(fiMap, "thumbnail", thumbnail)
		if len(fiMap) > 0 {
			userData[storageutil.FeedItemDataKey] = fiMap
		}
	}

	if len(userData) == 0 {
		return nil
	}
	return userData
}

func mapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func setStrIfNonEmpty(m map[string]any, key, val string) {
	if val != "" {
		m[key] = val
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
