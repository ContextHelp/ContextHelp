package steps

import (
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// itemsToEnqueueKey is the metadata key the worker reads once a container
// object is stored: it enqueues one job per entry, taking the entry's
// "content" as payload, "source" as source and "pipeline" as pipeline.
const itemsToEnqueueKey = storageutil.MetadataItemsToEnqueueKey

// Item pipelines a fan-out hands its items to: text is embedded as is, a
// bare URL is fetched first, an audio enclosure routes to podcast.local, and a
// YouTube item routes to youtube.captions.
const (
	itemTextPipeline            = "text.long"
	itemURLPipeline             = "url.generic"
	itemPodcastLocalPipeline    = "podcast.local"
	itemYouTubeCaptionsPipeline = "youtube.captions"
)

// fanOutItem is one item a splitter stages for ingestion as an object of
// its own.
type fanOutItem struct {
	Title         string
	Content       string // payload: the item's text, or its URL when it has none
	Source        string
	Pipeline      string // empty picks itemPipeline(Content)
	Language      string // optional BCP-47 language hint from collection/feed settings
	SourceKey     string // canonical dedup key (e.g. rss:<hex32>, youtube:<id>)
	CollectionID  string // owning collection ID for membership linking
	FeedID        string // owning feed ID for feed_items linking
	FeedURL       string
	GUID          string
	Link          string
	Published     string
	EnclosureURL  string
	EnclosureType string
	ShowNotes     string // HTML/text show notes kept in metadata, never body
	VideoID       string // case-preserving YouTube video ID when present
	ChannelID     string // YouTube channel ID when present
	Thumbnail     string // episode/video thumbnail URL when present
}

// itemPipeline picks the content pipeline for an item payload.
func itemPipeline(content string) string {
	c := strings.TrimSpace(content)
	if !strings.ContainsAny(c, " \t\n") && (strings.HasPrefix(c, "http://") || strings.HasPrefix(c, "https://")) {
		return itemURLPipeline
	}
	return itemTextPipeline
}

// stageItems appends items with a payload to the container's
// items_to_enqueue, and names each on the container's graph as an artifact
// node the container contains, keyed by the item's source: item IDs exist
// only once the worker stores them.
func stageItems(draft *storage.KnowledgeObject, items []fanOutItem) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}
	pending, _ := draft.Metadata[itemsToEnqueueKey].([]map[string]any)
	if pending == nil {
		pending = make([]map[string]any, 0, len(items))
	}
	for _, it := range items {
		if strings.TrimSpace(it.Content) == "" {
			continue
		}
		p := it.Pipeline
		if p == "" {
			p = itemPipeline(it.Content)
		}
		entry := map[string]any{
			"title":    it.Title,
			"content":  it.Content,
			"source":   it.Source,
			"pipeline": p,
		}
		setEntryIfNotEmpty(entry, "language", it.Language)
		setEntryIfNotEmpty(entry, "source_key", it.SourceKey)
		setEntryIfNotEmpty(entry, "collection_id", it.CollectionID)
		setEntryIfNotEmpty(entry, "feed_id", it.FeedID)
		setEntryIfNotEmpty(entry, "feed_url", it.FeedURL)
		setEntryIfNotEmpty(entry, "guid", it.GUID)
		setEntryIfNotEmpty(entry, "link", it.Link)
		setEntryIfNotEmpty(entry, "published", it.Published)
		setEntryIfNotEmpty(entry, "enclosure_url", it.EnclosureURL)
		setEntryIfNotEmpty(entry, "enclosure_type", it.EnclosureType)
		setEntryIfNotEmpty(entry, "show_notes", it.ShowNotes)
		setEntryIfNotEmpty(entry, "video_id", it.VideoID)
		setEntryIfNotEmpty(entry, "channel_id", it.ChannelID)
		setEntryIfNotEmpty(entry, "thumbnail", it.Thumbnail)

		pending = append(pending, entry)
		if draft.ID == "" {
			continue
		}
		if draft.Graph == nil {
			draft.Graph = &storage.ObjectGraph{}
		}
		// Artifact ordinal 0 is the stored original's; items take the next free one.
		nodeOrdinal := storage.FreeOrdinal(draft.Graph, draft.ID, storage.NodeTypeArtifact, 0)
		nodeID := storage.NewNodeID(draft.ID, storage.NodeTypeArtifact, nodeOrdinal)
		draft.Graph.Nodes = append(draft.Graph.Nodes, storage.GraphNode{
			ID:       nodeID,
			NodeType: storage.NodeTypeArtifact,
			Label:    it.Title,
			Order:    nodeOrdinal,
			Metadata: map[string]any{"source": it.Source, "pipeline": p},
		})
		draft.Graph.Edges = append(draft.Graph.Edges, storage.GraphEdge{
			ID:       fmt.Sprintf("%s->%s", draft.ID, nodeID),
			FromID:   draft.ID,
			ToID:     nodeID,
			EdgeType: storage.EdgeTypeContains,
		})
	}
	draft.Metadata[itemsToEnqueueKey] = pending
}

func setEntryIfNotEmpty(m map[string]any, key, val string) {
	if strings.TrimSpace(val) != "" {
		m[key] = val
	}
}

// firstString returns the first non-empty string value among keys of m.
func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, _ := m[k].(string); strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
