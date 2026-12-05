package dpkmsclient

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const feedsPath = "/api/v1/feeds"

// FeedBackfillSummary reports the outcome of a YouTube back-catalog fill.
type FeedBackfillSummary struct {
	Total        int      `json:"total"`
	Enqueued     int      `json:"enqueued"`
	Deduplicated int      `json:"deduplicated"`
	JobIDs       []string `json:"job_ids,omitempty"`
}

// FeedCreate is the body of POST /api/v1/feeds.
type FeedCreate struct {
	URL      string                      `json:"url"`
	Format   string                      `json:"format,omitempty"`
	Medium   string                      `json:"medium,omitempty"`
	Profile  string                      `json:"profile,omitempty"`
	Settings *storage.CollectionSettings `json:"settings,omitempty"`
	Backfill int                         `json:"backfill,omitempty"`
}

// FeedCreateResult is the response of POST /api/v1/feeds.
type FeedCreateResult struct {
	*storage.Feed
	Collection *storage.Collection  `json:"collection,omitempty"`
	Backfill   *FeedBackfillSummary `json:"backfill,omitempty"`
}

// CreateFeed creates a feed subscription (POST /api/v1/feeds).
func (c *Client) CreateFeed(ctx context.Context, req FeedCreate) (*FeedCreateResult, error) {
	var out FeedCreateResult
	if err := c.Post(ctx, feedsPath, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
