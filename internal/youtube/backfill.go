package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// BackfillItem is one metadata-only video entry produced by yt-dlp flat
// playlist listing. VideoID, GUID, and SourceKey preserve exact case.
// Published is empty ("") when flat metadata carries no timestamp/upload_date.
type BackfillItem struct {
	VideoID   string `json:"video_id"`
	ChannelID string `json:"channel_id,omitempty"`
	GUID      string `json:"guid"`
	SourceKey string `json:"source_key"`
	Title     string `json:"title"`
	Link      string `json:"link"`
	Published string `json:"published"`
	Duration  int64  `json:"duration,omitempty"`
	Thumbnail string `json:"thumbnail,omitempty"`
}

// ToFeedItemMap converts a BackfillItem to the feed item map shape consumed by
// item_deduplicator and item_enqueuer.
func (b BackfillItem) ToFeedItemMap() map[string]any {
	m := map[string]any{
		"guid":       b.GUID,
		"source_key": b.SourceKey,
		"video_id":   b.VideoID,
		"title":      b.Title,
		"link":       b.Link,
		"published":  b.Published,
		"content":    "",
	}
	if b.ChannelID != "" {
		m["channel_id"] = b.ChannelID
	}
	if b.Duration > 0 {
		m["duration"] = b.Duration
	}
	if b.Thumbnail != "" {
		m["thumbnail"] = b.Thumbnail
	}
	return m
}

// BackfillListing is the parsed result of a bounded metadata-only flat listing.
type BackfillListing struct {
	ChannelID string
	Title     string
	Items     []BackfillItem
}

type ytdlpFlatOutput struct {
	ID        string           `json:"id"`
	ChannelID string           `json:"channel_id"`
	Channel   string           `json:"channel"`
	Title     string           `json:"title"`
	Entries   []ytdlpFlatEntry `json:"entries"`
}

type ytdlpThumbnail struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type ytdlpFlatEntry struct {
	ID         string           `json:"id"`
	URL        string           `json:"url"`
	Title      string           `json:"title"`
	Duration   *float64         `json:"duration"`
	Timestamp  *int64           `json:"timestamp"`
	UploadDate string           `json:"upload_date"`
	Thumbnails []ytdlpThumbnail `json:"thumbnails"`
	ChannelID  string           `json:"channel_id"`
}

// ListBackfill lists up to limit entries from a YouTube channel or playlist URL
// using yt-dlp metadata-only flat listing (--flat-playlist --playlist-end N -J).
// Media is never downloaded. Published dates remain empty when absent from flat
// metadata and are never fabricated.
func ListBackfill(ctx context.Context, sourceURL string, limit int) (*BackfillListing, error) {
	if limit <= 0 {
		return nil, errors.New("backfill limit must be positive")
	}
	sourceURL = strings.TrimSpace(sourceURL)
	if sourceURL == "" {
		return nil, errors.New("source URL is required for backfill")
	}

	stdout, err := runYTDLPMetadata(
		ctx,
		"--flat-playlist",
		"--playlist-end", strconv.Itoa(limit),
		"-J",
		sourceURL,
	)
	if err != nil {
		return nil, err
	}

	return parseBackfillJSON(stdout, limit)
}

func parseBackfillJSON(raw string, limit int) (*BackfillListing, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == jsonNull {
		return nil, fmt.Errorf("%w: empty metadata response", ErrNotFound)
	}
	var doc ytdlpFlatOutput
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil {
		return nil, fmt.Errorf("parse yt-dlp flat listing: %w", err)
	}

	topChannelID := strings.TrimSpace(doc.ChannelID)
	if topChannelID == "" && strings.HasPrefix(strings.TrimSpace(doc.ID), "UC") {
		topChannelID = strings.TrimSpace(doc.ID)
	}

	capHint := len(doc.Entries)
	if limit > 0 && capHint > limit {
		capHint = limit
	}
	items := make([]BackfillItem, 0, capHint)
	for _, entry := range doc.Entries {
		if limit > 0 && len(items) >= limit {
			break
		}
		item, ok := convertFlatEntry(entry, topChannelID)
		if !ok {
			continue
		}
		items = append(items, item)
	}

	title := strings.TrimSpace(doc.Channel)
	if title == "" {
		title = strings.TrimSpace(doc.Title)
	}

	return &BackfillListing{
		ChannelID: topChannelID,
		Title:     title,
		Items:     items,
	}, nil
}

func convertFlatEntry(entry ytdlpFlatEntry, fallbackChannelID string) (BackfillItem, bool) {
	videoID := strings.TrimSpace(entry.ID)
	if videoID == "" {
		return BackfillItem{}, false
	}

	link := strings.TrimSpace(entry.URL)
	if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
		link = WatchURL(videoID)
	}

	channelID := strings.TrimSpace(entry.ChannelID)
	if channelID == "" {
		channelID = fallbackChannelID
	}

	var duration int64
	if entry.Duration != nil && *entry.Duration > 0 {
		duration = int64(math.Round(*entry.Duration))
	}

	return BackfillItem{
		VideoID:   videoID,
		ChannelID: channelID,
		GUID:      VideoGUID(videoID),
		SourceKey: VideoSourceKey(videoID),
		Title:     strings.TrimSpace(entry.Title),
		Link:      link,
		Published: formatFlatPublished(entry.Timestamp, entry.UploadDate),
		Duration:  duration,
		Thumbnail: pickThumbnailURL(entry.Thumbnails),
	}, true
}

// formatFlatPublished formats an explicit timestamp or YYYYMMDD upload_date.
// Returns "" when both are absent; never fabricates a current or synthetic date.
func formatFlatPublished(ts *int64, uploadDate string) string {
	if ts != nil && *ts > 0 {
		return time.Unix(*ts, 0).UTC().Format(time.RFC3339)
	}
	d := strings.TrimSpace(uploadDate)
	if len(d) == 8 {
		if parsed, err := time.Parse("20060102", d); err == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func pickThumbnailURL(thumbs []ytdlpThumbnail) string {
	bestURL := ""
	bestWidth := -1
	for _, th := range thumbs {
		u := strings.TrimSpace(th.URL)
		if u == "" {
			continue
		}
		if bestURL == "" || th.Width > bestWidth {
			bestURL = u
			bestWidth = th.Width
		}
	}
	return bestURL
}
