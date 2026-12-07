package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const testPodcastFeedXML = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Sleep Science Podcast</title>
    <language>en-US</language>
    <item>
      <guid>ep-guid-3</guid>
      <title>Episode 3: Deep Sleep Architecture</title>
      <link>https://pod.example/ep3</link>
      <description>Slow wave sleep protocols.</description>
      <pubDate>Mon, 12 May 2025 10:00:00 +0000</pubDate>
      <enclosure url="https://cdn.example/ep3.mp3" type="audio/mpeg" length="12345"/>
    </item>
    <item>
      <guid>ep-guid-2</guid>
      <title>Episode 2: Circadian Light</title>
      <link>https://pod.example/ep2</link>
      <description>Morning light exposure.</description>
      <pubDate>Mon, 05 May 2025 10:00:00 +0000</pubDate>
      <enclosure url="https://cdn.example/ep2.mp3" type="audio/mpeg" length="12345"/>
    </item>
    <item>
      <guid>ep-guid-1</guid>
      <title>Episode 1: Foundations</title>
      <link>https://pod.example/ep1</link>
      <description>Introduction to neuroscience.</description>
      <pubDate>Sat, 01 Mar 2025 10:00:00 +0000</pubDate>
      <enclosure url="https://cdn.example/ep1.mp3" type="audio/mpeg" length="12345"/>
    </item>
  </channel>
</rss>`

func newTestServiceAllowPrivate(t *testing.T) *Service {
	t.Helper()
	svc := newTestService(t)
	svc.Cfg.Fetch.AllowPrivate = true
	guard := safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}})
	pipes, err := builtins.ConfiguredRegistryWithOpts(builtins.BuildOpts{FetchGuard: guard})
	require.NoError(t, err)
	svc.Pipes = pipes
	return svc
}

func TestCreateFeedDryRunZeroWritesAndTranscriptNotice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(testPodcastFeedXML))
	}))
	defer srv.Close()

	svc := newTestServiceAllowPrivate(t)
	ctx := ownerCtx()

	// Pre-store episode 2 with a transcript mentioning "sleep architecture".
	now := time.Now()
	ep2Key := pipesteps.RSSSourceKey(srv.URL+"/rss", "ep-guid-2")
	require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID:         "obj_ep2",
		Type:       "url",
		Status:     storage.ObjectStatusActive,
		ProfileID:  "research",
		SourceKey:  ep2Key,
		RawContent: "Stored transcript mentioning sleep architecture clearly.",
		CreatedAt:  now,
		UpdatedAt:  now,
	}))

	res, err := svc.CreateFeedWithResult(ctx, srv.URL+"/rss", "rss", FeedOptions{
		ProfileID: "research",
		Episodes:  `"sleep architecture"`,
		DryRun:    true,
	})
	require.NoError(t, err)
	assert.True(t, res.DryRun)
	assert.Nil(t, res.Feed)
	assert.Nil(t, res.Collection)
	assert.Equal(t, 3, res.TotalCandidates)
	require.Len(t, res.Matched, 2, "must match ep-3 by title and ep-2 by stored transcript")
	assert.Equal(t, "ep-guid-3", res.Matched[0].GUID)
	assert.False(t, res.Matched[0].AlreadyStored)
	assert.Equal(t, "ep-guid-2", res.Matched[1].GUID)
	assert.True(t, res.Matched[1].AlreadyStored)
	assert.True(t, res.TranscriptUnavailable)
	assert.NotEmpty(t, res.Note)

	// Dry-run created zero feeds, zero collections, and zero jobs.
	feeds, err := svc.ListFeeds(ctx, storage.FeedFilter{})
	require.NoError(t, err)
	assert.Empty(t, feeds)
	cols, err := svc.ListCollections(ctx, storage.CollectionFilter{})
	require.NoError(t, err)
	assert.Empty(t, cols)
	jobsList, _, err := svc.store.Jobs().List(ctx, storage.JobFilter{})
	require.NoError(t, err)
	assert.Empty(t, jobsList)
}

func TestSyncFeedSelectiveEpisodesYouTubeBoundedDateLookup(t *testing.T) {
	const flatJSON = `{
		"id": "UCSHZKyawb77ixDdsGog4iWA",
		"channel": "Demo Channel",
		"channel_id": "UCSHZKyawb77ixDdsGog4iWA",
		"entries": [
			{"id": "VidNew00001", "url": "https://www.youtube.com/watch?v=VidNew00001", "title": "New Video", "timestamp": null},
			{"id": "VidMid00002", "url": "https://www.youtube.com/watch?v=VidMid00002", "title": "Mid Video", "timestamp": null},
			{"id": "VidOld00003", "url": "https://www.youtube.com/watch?v=VidOld00003", "title": "Old Video", "timestamp": null}
		]
	}`

	dates := map[string]string{
		"https://www.youtube.com/watch?v=VidNew00001": "20250512\n",
		"https://www.youtube.com/watch?v=VidMid00002": "20250505\n",
		"https://www.youtube.com/watch?v=VidOld00003": "20250110\n",
	}
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "--flat-playlist") {
			return flatJSON, "", 0, nil
		}
		if slices.Contains(args, "--print") {
			return dates[args[len(args)-1]], "", 0, nil
		}
		return "", "", 1, assert.AnError
	}

	svc := newTestServiceAllowPrivate(t)
	ctx := providers.WithCommandRunner(ownerCtx(), runner)

	feedRes, err := svc.CreateFeedWithResult(ctx, "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA", "", FeedOptions{
		ProfileID: "research",
	})
	require.NoError(t, err)

	// Dry-run date range on YouTube performs bounded upload_date lookups and enqueues zero jobs.
	dryRes, err := svc.SyncFeedWithOptions(ctx, feedRes.Feed.ID, FeedSyncOptions{
		Episodes:       "05/01/2025..05/15/2025",
		DryRun:         true,
		MaxDateLookups: 5,
	})
	require.NoError(t, err)
	assert.True(t, dryRes.DryRun)
	assert.Equal(t, 3, dryRes.DateLookups)
	assert.False(t, dryRes.DateLookupCapped)
	require.Len(t, dryRes.Matched, 2)
	assert.Equal(t, "youtube:VidNew00001", dryRes.Matched[0].SourceKey)
	assert.Equal(t, "youtube:VidMid00002", dryRes.Matched[1].SourceKey)

	// Live selective sync enqueues only the matched episodes.
	syncRes, err := svc.SyncFeedWithOptions(ctx, feedRes.Feed.ID, FeedSyncOptions{
		Episodes:       "2025-05-12",
		MaxDateLookups: 5,
	})
	require.NoError(t, err)
	assert.False(t, syncRes.DryRun)
	assert.Equal(t, 1, syncRes.Enqueued)
	require.Len(t, syncRes.JobIDs, 1)

	job, err := svc.store.Jobs().Get(ownerCtx(), syncRes.JobIDs[0])
	require.NoError(t, err)
	assert.Equal(t, "youtube:VidNew00001", job.UserSourceKey)
	assert.Equal(t, "youtube.captions", job.Pipeline)
}

func TestOneOffCaptureNormalizesYouTubeAndDeduplicatesOnFeedSync(t *testing.T) {
	svc := newTestServiceAllowPrivate(t)
	ctx := ownerCtx()

	sel, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Sleep-Notes",
		Medium:    storage.MediumYouTube,
		ProfileID: "research",
		Settings:  storage.CollectionSettings{Language: "en"},
	})
	require.NoError(t, err)

	// 1. One-off capture of a youtu.be short URL normalizes to canonical case-preserving youtube:<id>.
	res, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{
		Content:    "https://youtu.be/AbCdEf12345?si=share",
		Type:       "url",
		Profile:    "research",
		Collection: "sleep_notes",
	})
	require.NoError(t, err)
	require.NotEmpty(t, res.JobID)

	job, err := svc.store.Jobs().Get(ctx, res.JobID)
	require.NoError(t, err)
	assert.Equal(t, "youtube:AbCdEf12345", job.UserSourceKey)
	assert.Equal(t, "youtube.captions", job.Pipeline)
	assert.Equal(t, "https://www.youtube.com/watch?v=AbCdEf12345", job.Source)
	colData, ok := job.UserData[storageutil.CollectionDataKey].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, sel.ID, colData[storageutil.CollectionIDKey])
	assert.Equal(t, "en", colData[storageutil.CollectionLanguageKey])

	// Simulate the worker persisting the captured object and linking it into sel (home=true).
	now := time.Now()
	require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID:        "obj_yt_oneoff",
		Type:      "url",
		Status:    storage.ObjectStatusActive,
		ProfileID: "research",
		SourceKey: job.UserSourceKey,
		CreatedAt: now,
		UpdatedAt: now,
	}))
	_, err = svc.AddCollectionItem(ctx, &storage.CollectionItem{
		CollectionID: sel.ID,
		ObjectID:     "obj_yt_oneoff",
		ItemKey:      job.UserSourceKey,
		Home:         true,
	})
	require.NoError(t, err)

	// 2. Adding the same episode URL to a second selection reuses the existing object with ZERO new job.
	sel2, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Favorites",
		Medium:    storage.MediumYouTube,
		ProfileID: "research",
	})
	require.NoError(t, err)

	res2, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{
		Content:    "https://www.youtube.com/shorts/AbCdEf12345",
		Type:       "url",
		Profile:    "research",
		Collection: sel2.ID,
	})
	require.NoError(t, err)
	assert.Empty(t, res2.JobID, "already-stored episode must enqueue zero jobs")
	assert.Equal(t, "obj_yt_oneoff", res2.ObjectID)

	sel2Items, err := svc.ListCollectionItems(ctx, sel2.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, sel2Items, 1)
	assert.Equal(t, "obj_yt_oneoff", sel2Items[0].ObjectID)
	assert.False(t, sel2Items[0].Home, "secondary selection must not override home=true")

	// 3. Subsequent feed.sync (item_deduplicator) deduplicates the YouTube video with zero new child job!
	feed, err := svc.CreateFeedWithSettings(ctx, "https://www.youtube.com/channel/UC123456", "", FeedOptions{
		ProfileID: "research",
	})
	require.NoError(t, err)
	feedCol, err := svc.GetFeedSettings(ctx, feed.ID)
	require.NoError(t, err)

	dedup := pipesteps.NewItemDeduplicator(
		svc.store.FeedItems(),
		pipesteps.WithDeduplicatorObjects(svc.store.Objects()),
		pipesteps.WithDeduplicatorCollections(svc.store.Collections()),
	)
	draft := &storage.KnowledgeObject{
		ProfileID: "research",
		Metadata: map[string]any{
			"feed_id":  feed.ID,
			"feed_url": feed.URL,
			storageutil.MetadataDataKey: map[string]any{
				storageutil.CollectionDataKey: map[string]any{
					storageutil.CollectionIDKey: feedCol.ID,
				},
			},
			"feed_items": []map[string]any{
				{
					"guid":     "yt:video:AbCdEf12345",
					"video_id": "AbCdEf12345",
					"title":    "Same Episode",
					"link":     "https://www.youtube.com/watch?v=AbCdEf12345",
				},
			},
		},
	}
	out, err := dedup.Run(ctx, draft)
	require.NoError(t, err)
	assert.Empty(t, out.Metadata["feed_items_new"], "subsequent feed.sync must not enqueue a duplicate job")
	known, _ := out.Metadata["feed_items_known"].([]map[string]any)
	require.Len(t, known, 1)
	assert.Equal(t, "obj_yt_oneoff", known[0]["existing_object_id"])
}

func TestOneOffCaptureNormalizesRSSAudioAndDeduplicatesOnFeedSync(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(testPodcastFeedXML))
	}))
	defer srv.Close()

	svc := newTestServiceAllowPrivate(t)
	// Register podcast.local stub so AnalyzeSubmission routes audio URLs to it.
	svc.Pipes.Upsert("podcast.local", &pipeline.Pipeline{PipelineName: "podcast.local"})
	ctx := ownerCtx()

	feed, err := svc.CreateFeedWithSettings(ctx, srv.URL+"/rss", "rss", FeedOptions{
		ProfileID: "research",
		Medium:    storage.MediumPodcast,
	})
	require.NoError(t, err)

	// One-off capture of an enclosure URL from the subscribed feed normalizes to canonical rss:<hash(feed_url+"\n"+guid)>.
	res, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{
		Content: "https://cdn.example/ep3.mp3",
		Type:    "url",
		Profile: "research",
	})
	require.NoError(t, err)
	require.NotEmpty(t, res.JobID)

	job, err := svc.store.Jobs().Get(ctx, res.JobID)
	require.NoError(t, err)
	wantKey := pipesteps.RSSSourceKey(feed.URL, "ep-guid-3")
	assert.Equal(t, wantKey, job.UserSourceKey)
	assert.Equal(t, "podcast.local", job.Pipeline)

	// Persist the object and verify subsequent selective feed sync deduplicates with zero duplicate job.
	now := time.Now()
	require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID:        "obj_rss_ep3",
		Type:      "url",
		Status:    storage.ObjectStatusActive,
		ProfileID: "research",
		SourceKey: wantKey,
		CreatedAt: now,
		UpdatedAt: now,
	}))

	syncRes, err := svc.SyncFeedWithOptions(ctx, feed.ID, FeedSyncOptions{Episodes: "-1"})
	require.NoError(t, err)
	assert.Equal(t, 0, syncRes.Enqueued)
	assert.Equal(t, 1, syncRes.Deduplicated)
}
