package dpkmsclient

import (
	"context"
	"net/url"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const feedsPath = "/api/v1/feeds"

// EpisodeMatch describes one episode matched by an --episodes spec or dry-run preview.
type EpisodeMatch struct {
	GUID          string `json:"guid,omitempty"`
	SourceKey     string `json:"source_key,omitempty"`
	VideoID       string `json:"video_id,omitempty"`
	Title         string `json:"title,omitempty"`
	Link          string `json:"link,omitempty"`
	Published     string `json:"published,omitempty"`
	EnclosureURL  string `json:"enclosure_url,omitempty"`
	AlreadyStored bool   `json:"already_stored,omitempty"`
}

// FeedBackfillSummary reports the outcome of a YouTube back-catalog fill.
type FeedBackfillSummary struct {
	Total        int      `json:"total"`
	Enqueued     int      `json:"enqueued"`
	Deduplicated int      `json:"deduplicated"`
	JobIDs       []string `json:"job_ids,omitempty"`
}

// FeedCreate is the body of POST /api/v1/feeds.
type FeedCreate struct {
	URL            string                      `json:"url"`
	Format         string                      `json:"format,omitempty"`
	Medium         string                      `json:"medium,omitempty"`
	Profile        string                      `json:"profile,omitempty"`
	Settings       *storage.CollectionSettings `json:"settings,omitempty"`
	Backfill       int                         `json:"backfill,omitempty"`
	Episodes       string                      `json:"episodes,omitempty"`
	DryRun         bool                        `json:"dry_run,omitempty"`
	MaxDateLookups int                         `json:"max_date_lookups,omitempty"`
}

// FeedCreateResult is the response of POST /api/v1/feeds.
type FeedCreateResult struct {
	*storage.Feed
	Collection            *storage.Collection  `json:"collection,omitempty"`
	Backfill              *FeedBackfillSummary `json:"backfill,omitempty"`
	DryRun                bool                 `json:"dry_run,omitempty"`
	FeedURL               string               `json:"feed_url,omitempty"`
	Matched               []EpisodeMatch       `json:"matched,omitempty"`
	TotalCandidates       int                  `json:"total_candidates,omitempty"`
	DateLookups           int                  `json:"date_lookups,omitempty"`
	DateLookupCapped      bool                 `json:"date_lookup_capped,omitempty"`
	TranscriptUnavailable bool                 `json:"transcript_unavailable,omitempty"`
	Note                  string               `json:"note,omitempty"`
}

// FeedSyncRequest is the optional body of POST /api/v1/feeds/{id}/sync.
type FeedSyncRequest struct {
	Episodes       string `json:"episodes,omitempty"`
	DryRun         bool   `json:"dry_run,omitempty"`
	MaxDateLookups int    `json:"max_date_lookups,omitempty"`
}

// FeedSyncResult is the response of POST /api/v1/feeds/{id}/sync.
type FeedSyncResult struct {
	JobID                 string         `json:"job_id,omitempty"`
	DryRun                bool           `json:"dry_run,omitempty"`
	EpisodesSpec          string         `json:"episodes,omitempty"`
	Matched               []EpisodeMatch `json:"matched,omitempty"`
	TotalCandidates       int            `json:"total_candidates,omitempty"`
	Enqueued              int            `json:"enqueued,omitempty"`
	Deduplicated          int            `json:"deduplicated,omitempty"`
	JobIDs                []string       `json:"job_ids,omitempty"`
	DateLookups           int            `json:"date_lookups,omitempty"`
	DateLookupCapped      bool           `json:"date_lookup_capped,omitempty"`
	TranscriptUnavailable bool           `json:"transcript_unavailable,omitempty"`
	Note                  string         `json:"note,omitempty"`
}

// CreateFeed creates a feed subscription (POST /api/v1/feeds).
func (c *Client) CreateFeed(ctx context.Context, req FeedCreate) (*FeedCreateResult, error) {
	var out FeedCreateResult
	if err := c.Post(ctx, feedsPath, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SyncFeed triggers a feed sync or selective episode sync / dry-run preview
// (POST /api/v1/feeds/{id}/sync).
func (c *Client) SyncFeed(ctx context.Context, id string, req FeedSyncRequest) (*FeedSyncResult, error) {
	var body any
	if req.Episodes != "" || req.DryRun || req.MaxDateLookups > 0 {
		body = req
	}
	var out FeedSyncResult
	if err := c.Post(ctx, feedsPath+"/"+url.PathEscape(id)+"/sync", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
