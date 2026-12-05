package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

const testYTDLPFlatJSON = `{
  "id": "UCSHZKyawb77ixDdsGog4iWA",
  "channel": "Lex Fridman",
  "channel_id": "UCSHZKyawb77ixDdsGog4iWA",
  "title": "Lex Fridman - Videos",
  "entries": [
    {
      "id": "AbCdEf12345",
      "url": "https://www.youtube.com/watch?v=AbCdEf12345",
      "title": "Mixed Case Video",
      "duration": 3600,
      "timestamp": null,
      "thumbnails": [{"url": "https://i.ytimg.com/vi/AbCdEf12345/hq720.jpg", "width": 720, "height": 404}]
    },
    {
      "id": "abcdef12345",
      "url": "https://www.youtube.com/watch?v=abcdef12345",
      "title": "Lower Case Video",
      "duration": 1800,
      "timestamp": null,
      "thumbnails": [{"url": "https://i.ytimg.com/vi/abcdef12345/hq720.jpg", "width": 720, "height": 404}]
    }
  ]
}`

func TestCreateFeedResolvesYouTubeChannelAndPlaylist(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	cases := []struct {
		name     string
		inputURL string
		wantURL  string
	}{
		{
			name:     "channel URL",
			inputURL: "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA/videos",
			wantURL:  "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA",
		},
		{
			name:     "playlist URL",
			inputURL: "https://www.youtube.com/playlist?list=PL_abc123",
			wantURL:  "https://www.youtube.com/feeds/videos.xml?playlist_id=PL_abc123",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := svc.CreateFeedWithResult(ctx, tc.inputURL, "", FeedOptions{ProfileID: "research"})
			require.NoError(t, err)
			assert.Equal(t, tc.wantURL, res.Feed.URL)
			assert.Equal(t, "atom", res.Feed.Format)
			require.NotNil(t, res.Collection)
			assert.Equal(t, storage.MediumYouTube, res.Collection.Medium)
			assert.Equal(t, "research", res.Collection.ProfileID)
			assert.Nil(t, res.Backfill)
		})
	}
}

func TestCreateFeedResolvesYouTubeHandleAndBackfillsWithPreDedup(t *testing.T) {
	svc := newTestService(t)

	// Pre-populate an already-ingested object for mixed-case ID in profile "research".
	now := time.Now()
	require.NoError(t, svc.store.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID:        "obj_existing_yt",
		Type:      "url",
		Status:    storage.ObjectStatusActive,
		ProfileID: "research",
		SourceKey: "youtube:AbCdEf12345",
		CreatedAt: now,
		UpdatedAt: now,
	}))

	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.15\n", "", 0, nil
		}
		return testYTDLPFlatJSON, "", 0, nil
	}
	ctx := providers.WithCommandRunner(ownerCtx(), runner)

	res, err := svc.CreateFeedWithResult(ctx, "https://www.youtube.com/@lexfridman", "", FeedOptions{
		ProfileID: "research",
		Settings:  &storage.CollectionSettings{Language: "en-US"},
		Backfill:  2,
	})
	require.NoError(t, err)

	assert.Equal(t, "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA", res.Feed.URL)
	assert.Equal(t, "atom", res.Feed.Format)
	assert.Equal(t, "Lex Fridman", res.Feed.Title)
	assert.Equal(t, storage.MediumYouTube, res.Collection.Medium)

	// Backfill: 2 total; mixed-case video deduplicated via Objects().GetBySourceKey,
	// lower-case video is distinct (case-preserving!) and enqueued.
	require.NotNil(t, res.Backfill)
	assert.Equal(t, 2, res.Backfill.Total)
	assert.Equal(t, 1, res.Backfill.Deduplicated)
	assert.Equal(t, 1, res.Backfill.Enqueued)
	require.Len(t, res.Backfill.JobIDs, 1)

	// Verify existing object was linked into feed_items and collection_items.
	exists, err := svc.store.FeedItems().ExistsByGUID(ownerCtx(), res.Feed.ID, "yt:video:AbCdEf12345")
	require.NoError(t, err)
	assert.True(t, exists, "deduplicated video must be recorded in feed_items")

	colItems, err := svc.store.Collections().ListItems(ownerCtx(), res.Collection.ID, 10, 0)
	require.NoError(t, err)
	require.Len(t, colItems, 1)
	assert.Equal(t, "obj_existing_yt", colItems[0].ObjectID)
	assert.Equal(t, "yt:video:AbCdEf12345", colItems[0].ItemKey)

	// Verify enqueued child job carries case-preserving source_key and empty published omitted.
	job, err := svc.store.Jobs().Get(ownerCtx(), res.Backfill.JobIDs[0])
	require.NoError(t, err)
	assert.Equal(t, "youtube:abcdef12345", job.UserSourceKey)
	assert.Equal(t, "research", job.UserProfile)
	assert.Equal(t, "https://www.youtube.com/watch?v=abcdef12345", job.Source)

	fiData, ok := job.UserData[storageutil.FeedItemDataKey].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "yt:video:abcdef12345", fiData["guid"])
	assert.Equal(t, "abcdef12345", fiData["video_id"])
	_, hasPublished := fiData["published"]
	assert.False(t, hasPublished, "published must stay absent when flat listing has no timestamp")
}

func TestCreateFeedBackfillValidationAndErrorsLeaveNoFeed(t *testing.T) {
	svc := newTestService(t)

	t.Run("negative backfill rejected", func(t *testing.T) {
		_, err := svc.CreateFeedWithResult(ownerCtx(), "https://www.youtube.com/channel/UC1", "", FeedOptions{Backfill: -1})
		require.ErrorIs(t, err, ErrInvalidBackfill)
	})

	t.Run("backfill on non-YouTube feed rejected", func(t *testing.T) {
		_, err := svc.CreateFeedWithResult(ownerCtx(), "https://example.com/rss.xml", "rss", FeedOptions{Backfill: 5})
		require.ErrorIs(t, err, ErrInvalidBackfill)
	})

	t.Run("outdated yt-dlp rejected with min version", func(t *testing.T) {
		ctx := providers.WithCommandRunner(ownerCtx(), func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
			return "2026.10.01\n", "", 0, nil
		})
		_, err := svc.CreateFeedWithResult(ctx, "https://www.youtube.com/channel/UC1", "", FeedOptions{Backfill: 3})
		require.ErrorIs(t, err, youtube.ErrYTDLPOutdated)
		assert.Contains(t, err.Error(), youtube.MinYTDLPVersion)
	})

	t.Run("404 channel fails without leaking raw stderr", func(t *testing.T) {
		const rawMarker = "RAW_ERR_MARKER_404"
		ctx := providers.WithCommandRunner(ownerCtx(), func(_ context.Context, _ string, args ...string) (string, string, int, error) {
			if slices.Equal(args, []string{"--version"}) {
				return "2026.11.15\n", "", 0, nil
			}
			return "null\n", "ERROR: HTTP Error 404: Not Found " + rawMarker, 1, errors.New("exit status 1")
		})
		_, err := svc.CreateFeedWithResult(ctx, "https://www.youtube.com/@missing", "", FeedOptions{Backfill: 3})
		require.ErrorIs(t, err, youtube.ErrNotFound)
		assert.False(t, strings.Contains(err.Error(), rawMarker))
	})

	feeds, err := svc.ListFeeds(ownerCtx(), storage.FeedFilter{})
	require.NoError(t, err)
	assert.Empty(t, feeds, "failed feed creations must leave zero feeds behind")
}

func TestCreateFeedYouTubeBackfillRoutesToYouTubeCaptions(t *testing.T) {
	svc := newTestService(t)
	svc.Pipes = builtins.Registry()

	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return testYTDLPFlatJSON, "", 0, nil
	}
	ctx := providers.WithCommandRunner(ownerCtx(), runner)

	res, err := svc.CreateFeedWithResult(ctx, "https://www.youtube.com/@lexfridman", "", FeedOptions{
		ProfileID: "research",
		Backfill:  1,
	})
	require.NoError(t, err)
	require.NotNil(t, res.Backfill)
	require.Len(t, res.Backfill.JobIDs, 1)

	job, err := svc.store.Jobs().Get(ownerCtx(), res.Backfill.JobIDs[0])
	require.NoError(t, err)
	assert.Equal(t, "youtube.captions", job.Pipeline)
}
