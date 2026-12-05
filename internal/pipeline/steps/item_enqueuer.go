package steps

import (
	"context"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// ItemEnqueuer stages new items (Metadata["feed_items_new"]) for ingestion as
// objects of their own: one draft.Sections entry each on the container, and
// one Metadata["items_to_enqueue"] entry the worker turns into an item job.
// An item runs its own "pipeline" when set, else podcast.local for an audio
// enclosure, else youtube.captions for a YouTube item, else the text pipeline
// on its content, else the URL pipeline on its link. A feed sync whose
// collection overrides pipeline or language carries them as data
// (storageutil.CollectionDataKey); they are put on each item so the rule above
// and downstream steps honor them. Show notes of podcast audio and YouTube
// episodes are preserved in metadata ("show_notes"), never as item body text.
// It does NOT write to a job store to avoid circular dependencies.
type ItemEnqueuer struct {
	pipeline.BaseContract
}

// NewItemEnqueuer creates an ItemEnqueuer.
func NewItemEnqueuer() *ItemEnqueuer {
	return &ItemEnqueuer{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires: []string{"Metadata"},
			Produces: []string{"Sections", "Metadata", "Graph"},
		}),
	}
}

func (s *ItemEnqueuer) Name() string { return "item_enqueuer" }

func (s *ItemEnqueuer) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	rawItems, ok := draft.Metadata["feed_items_new"]
	if !ok {
		draft.Metadata[itemsToEnqueueKey] = []map[string]any{}
		return draft, nil
	}

	items, ok := rawItems.([]map[string]any)
	if !ok {
		return nil, fmt.Errorf("item_enqueuer: feed_items_new has unexpected type %T", rawItems)
	}

	overridePipeline := collectionSetting(draft.Metadata, storageutil.CollectionPipelineKey)
	overrideLanguage := collectionSetting(draft.Metadata, storageutil.CollectionLanguageKey)
	collectionMedium := collectionSetting(draft.Metadata, storageutil.CollectionMediumKey)
	collectionID := collectionSetting(draft.Metadata, storageutil.CollectionIDKey)
	feedID := feedIDFromMetadata(draft.Metadata)
	feedURL, _ := draft.Metadata["feed_url"].(string)
	feedLang, _ := draft.Metadata["feed_language"].(string)

	sections := make([]storage.Section, 0, len(items))
	staged := make([]fanOutItem, 0, len(items))
	for i, item := range items {
		title, _ := item["title"].(string)
		link, _ := item["link"].(string)
		guid, _ := item["guid"].(string)
		published, _ := item["published"].(string)
		content, _ := item["content"].(string)
		enclosureURL := strings.TrimSpace(firstString(item, "enclosure_url"))
		enclosureType := strings.TrimSpace(firstString(item, "enclosure_type"))
		sourceKey := ensureItemSourceKey(item, feedURL)
		isAudio := IsAudioEnclosure(enclosureURL, enclosureType)
		isYouTube := isYouTubeFeedItem(item) || collectionMedium == storage.MediumYouTube

		pipe := resolveItemPipeline(item, overridePipeline, isAudio, isYouTube)
		lang := resolveItemLanguage(item, overrideLanguage, feedLang, isAudio || isYouTube)
		payload, showNotes, source, secMeta := resolveItemPayload(item, isAudio, isYouTube, enclosureURL, enclosureType, link, content)

		sections = append(sections, storage.Section{
			Title:    title,
			Content:  payload,
			Order:    i,
			Metadata: secMeta,
		})

		staged = append(staged, fanOutItem{
			Title:         title,
			Content:       payload,
			Source:        source,
			Pipeline:      pipe,
			Language:      lang,
			SourceKey:     sourceKey,
			CollectionID:  collectionID,
			FeedID:        feedID,
			FeedURL:       feedURL,
			GUID:          guid,
			Link:          link,
			Published:     published,
			EnclosureURL:  enclosureURL,
			EnclosureType: enclosureType,
			ShowNotes:     showNotes,
			VideoID:       firstString(item, "video_id"),
			ChannelID:     firstString(item, "channel_id"),
			Thumbnail:     firstString(item, "thumbnail"),
		})
	}

	draft.Sections = sections
	draft.Metadata[itemsToEnqueueKey] = []map[string]any{}
	stageItems(draft, staged)
	return draft, nil
}

func resolveItemPipeline(item map[string]any, overridePipeline string, isAudio, isYouTube bool) string {
	if overridePipeline != "" {
		item["pipeline"] = overridePipeline
		return overridePipeline
	}
	if pipe := firstString(item, "pipeline"); pipe != "" {
		return pipe
	}
	if isAudio {
		return itemPodcastLocalPipeline
	}
	if isYouTube {
		return itemYouTubeCaptionsPipeline
	}
	return ""
}

func resolveItemLanguage(item map[string]any, overrideLanguage, feedLang string, preferFeedLang bool) string {
	if overrideLanguage != "" {
		item["language"] = overrideLanguage
		return overrideLanguage
	}
	if lang := firstString(item, "language"); lang != "" {
		return lang
	}
	if preferFeedLang && strings.TrimSpace(feedLang) != "" {
		return strings.TrimSpace(feedLang)
	}
	return ""
}

// collectionSetting returns a string setting the sync job carries for the
// feed's collection under key, or "" when absent.
func collectionSetting(md map[string]any, key string) string {
	data, _ := md[storageutil.MetadataDataKey].(map[string]any)
	col, _ := data[storageutil.CollectionDataKey].(map[string]any)
	v, _ := col[key].(string)
	return strings.TrimSpace(v)
}

func resolveItemPayload(item map[string]any, isAudio, isYouTube bool, enclosureURL, enclosureType, link, content string) (payload, showNotes, source string, secMeta map[string]any) {
	if isAudio {
		payload = enclosureURL
		showNotes = content
		source = firstString(item, "source", "link", "enclosure_url", "guid")
		secMeta = map[string]any{
			"enclosure_url": enclosureURL,
		}
		if enclosureType != "" {
			secMeta["enclosure_type"] = enclosureType
		}
		if strings.TrimSpace(showNotes) != "" {
			secMeta["show_notes"] = showNotes
		}
		return payload, showNotes, source, secMeta
	}

	if isYouTube {
		payload = link
		if payload == "" {
			payload = content
		}
		showNotes = firstString(item, "show_notes", "description", "content")
		source = firstString(item, "source", "link", "guid")
		secMeta = youtubeSectionMeta(item, showNotes)
		return payload, showNotes, source, secMeta
	}

	payload = link
	if content != "" {
		payload = content
	}
	showNotes = firstString(item, "show_notes", "description")
	source = firstString(item, "source", "link", "guid")
	return payload, showNotes, source, nil
}

func youtubeSectionMeta(item map[string]any, showNotes string) map[string]any {
	meta := map[string]any{}
	setIfNotEmpty(meta, "video_id", firstString(item, "video_id"))
	setIfNotEmpty(meta, "channel_id", firstString(item, "channel_id"))
	setIfNotEmpty(meta, "thumbnail", firstString(item, "thumbnail"))
	setIfNotEmpty(meta, "show_notes", showNotes)
	if len(meta) == 0 {
		return nil
	}
	return meta
}
