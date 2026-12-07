package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	gohttp "net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

func TestUS0419_SubscribeRSSCreatesShow(t *testing.T) {
	env := startUS0419Env(t, us0419Opts{})
	_, feedURL, _ := newUS0419PodcastServer(t, us0419LangEN, "ep-sub-01", us0419AudioBytes())

	resp, body := doUS0419JSON(t, gohttp.MethodPost, env.URL+"/api/v1/feeds", map[string]any{
		"url": feedURL, "format": us0419FeedFormat, "medium": storage.MediumPodcast,
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode, string(body))

	var created struct {
		ID         string              `json:"id"`
		Collection *storage.Collection `json:"collection"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.NotEmpty(t, created.ID)
	require.NotNil(t, created.Collection)
	assert.Equal(t, storage.CollectionKindFeed, created.Collection.Kind)
	assert.Equal(t, storage.MediumPodcast, created.Collection.Medium)
	assert.Equal(t, created.ID, created.Collection.FeedID)

	col, err := env.driver.Collections().GetByFeed(ownerCtx(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, created.Collection.ID, col.ID)
}

func TestUS0419_SubscribeYouTubeChannelPlaylist(t *testing.T) {
	env := startUS0419Env(t, us0419Opts{})

	chanRes, err := env.svc.CreateFeedWithResult(ownerCtx(), us0419ChannelURL, "", service.FeedOptions{})
	require.NoError(t, err)
	assert.Equal(t, "https://www.youtube.com/feeds/videos.xml?channel_id="+us0419ChannelID, chanRes.Feed.URL)
	assert.Equal(t, storage.CollectionKindFeed, chanRes.Collection.Kind)
	assert.Equal(t, storage.MediumYouTube, chanRes.Collection.Medium)

	plRes, err := env.svc.CreateFeedWithResult(ownerCtx(),
		"https://www.youtube.com/playlist?list=PL_us0419_list", "", service.FeedOptions{})
	require.NoError(t, err)
	assert.Equal(t, "https://www.youtube.com/feeds/videos.xml?playlist_id=PL_us0419_list", plRes.Feed.URL)
	assert.Equal(t, storage.CollectionKindFeed, plRes.Collection.Kind)
	assert.Equal(t, storage.MediumYouTube, plRes.Collection.Medium)

	notFoundRunner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{us0419VersionFlag}) {
			return us0419YTDLPVer, "", 0, nil
		}
		return "null\n", "ERROR: HTTP Error 404: Not Found", 1, errors.New("exit status 1")
	}
	_, err = env.svc.CreateFeedWithResult(providers.WithCommandRunner(ownerCtx(), notFoundRunner),
		"https://www.youtube.com/@unresolvable404", "", service.FeedOptions{})
	require.ErrorIs(t, err, youtube.ErrNotFound)

	feeds, err := env.svc.ListFeeds(ownerCtx(), storage.FeedFilter{})
	require.NoError(t, err)
	assert.Len(t, feeds, 2, "rejected YouTube URL must not persist a feed")
	cols, err := env.driver.Collections().List(ownerCtx(), storage.CollectionFilter{Kind: storage.CollectionKindFeed})
	require.NoError(t, err)
	assert.Len(t, cols, 2, "rejected YouTube URL must not persist a collection")
}

func TestUS0419_RSSEpisodeDownloadedAndSectioned(t *testing.T) {
	audio := us0419AudioBytes()
	env := startUS0419Env(t, us0419Opts{STT: &us0419FakeSTT{wantBytes: audio}})
	pod, feedURL, audioHits := newUS0419PodcastServer(t, us0419LangEN, "ep-rss-01", audio)

	res, allJobs := subscribeAndSyncUS0419(t, env, feedURL, us0419FeedFormat, storage.MediumPodcast, "", 2)
	require.Len(t, allJobs, 2)
	assert.Equal(t, int32(1), audioHits.Load(), "enclosure must download exactly once")

	ep, err := env.driver.Objects().GetBySourceKey(ownerCtx(), pipesteps.RSSSourceKey(res.Feed.URL, "ep-rss-01"), "")
	require.NoError(t, err)
	assert.Equal(t, us0419PipePodcast, ep.Pipeline)
	assert.NotEmpty(t, ep.Sections)
	assert.NotContains(t, ep.RawContent, "HTML show notes")
	assert.Contains(t, ep.Metadata["show_notes"], "HTML show notes")

	orig, hasOrig := blob.OriginalOf(ep)
	require.True(t, hasOrig, "audio original must be stored in BlobStore")
	rc, _, err := env.driver.Blobs().Get(ownerCtx(), orig.Key)
	require.NoError(t, err)
	storedBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	require.NoError(t, err)
	assert.Equal(t, audio, storedBytes)

	// Oversized enclosure fails loudly and leaves zero partial blobs.
	overDriver := storageutil.NewTestDriver(t)
	overPipes, err := builtins.ConfiguredRegistryWithOpts(builtins.BuildOpts{
		Factory:           us0419ProviderFactory(nil),
		Transcription:     &us0419FakeSTT{},
		BlobStore:         overDriver.Blobs(),
		EnclosureMaxBytes: 64,
		FetchGuard:        safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}}),
	})
	require.NoError(t, err)
	pipe, err := overPipes.Get(us0419PipePodcast)
	require.NoError(t, err)
	_, err = pipe.Steps[0].Run(ownerCtx(), &storage.KnowledgeObject{
		ID: "ep-oversized", RawContent: pod.URL + "/audio/ep-rss-01.mp3",
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "enclosure_max_bytes")
	blobs, err := overDriver.Blobs().List(ownerCtx(), "")
	require.NoError(t, err)
	assert.Empty(t, blobs)
}

func TestUS0419_TranscriptSegmentsCarryTimes(t *testing.T) {
	seg1 := "Bienvenue au café des sciences — épisode un."
	seg2 := "Le résumé couvre les systèmes distribués locaux."
	audio := us0419AudioBytes()
	stt := &us0419FakeSTT{
		wantBytes: audio,
		fullText:  seg1 + "\n" + seg2,
		segments: []providers.TranscriptSegment{
			{StartTime: 0, EndTime: 5 * time.Second, Text: seg1},
			{StartTime: 5 * time.Second, EndTime: 14 * time.Second, Text: seg2},
		},
	}
	env := startUS0419Env(t, us0419Opts{STT: stt})
	_, feedURL, _ := newUS0419PodcastServer(t, us0419LangFR, "ep-times-01", audio)

	res, _ := subscribeAndSyncUS0419(t, env, feedURL, us0419FeedFormat, storage.MediumPodcast, "", 2)
	ep, err := env.driver.Objects().GetBySourceKey(ownerCtx(), pipesteps.RSSSourceKey(res.Feed.URL, "ep-times-01"), "")
	require.NoError(t, err)
	assertUS0419TranscriptSegments(t, ep, []string{seg1, seg2}, []int64{0, 5000})
	assertUS0419TranscriptGraphNodes(t, ep, "", 2)
}

func TestUS0419_FeedLanguageStoredAndHinted(t *testing.T) {
	const feedLang = "fr-FR"
	audio := us0419AudioBytes()
	stt := &us0419FakeSTT{wantBytes: audio}
	env := startUS0419Env(t, us0419Opts{STT: stt})
	_, feedURL, _ := newUS0419PodcastServer(t, feedLang, "ep-lang-01", audio)

	res, _ := subscribeAndSyncUS0419(t, env, feedURL, us0419FeedFormat, storage.MediumPodcast, "", 2)
	assert.Empty(t, res.Collection.Settings.Language, "initial collection before sync has no override")

	updatedCol, err := env.driver.Collections().GetByFeed(ownerCtx(), res.Feed.ID)
	require.NoError(t, err)
	assert.Equal(t, feedLang, updatedCol.Settings.Language)
	assert.Equal(t, feedLang, stt.LastLanguage())

	roleCfg := config.ProviderBackendConfig{Backend: "whisper", Language: updatedCol.Settings.Language}
	assert.Equal(t, feedLang, roleCfg.Language)
}

func TestUS0419_YouTubeCaptionsTimedTranscript(t *testing.T) {
	const atomDesc = "Atom media:description show notes for the systems workshop."
	const metaJSON = `{"id":"` + us0419MixedVidID + `","title":"Systems Workshop","channel_id":"` + us0419ChannelID + `","language":"en","subtitles":{"en":[{"ext":"vtt","url":"https://www.youtube.com/api/timedtext?v=` + us0419MixedVidID + `&lang=en&fmt=vtt"}]}}`

	var calls [][]string
	runner := newUS0419YouTubeVTTRunner(t, us0419MixedVidID, metaJSON, us0419RollingVTT, &calls)
	env := startUS0419Env(t, us0419Opts{YouTubeRunner: runner})
	atomSrv := newUS0419YouTubeAtomServer(t, us0419MixedVidID, "Systems Workshop", atomDesc)

	_, allJobs := subscribeAndSyncUS0419(t, env, atomSrv.URL, us0419AtomFormat, storage.MediumYouTube, "", 2)
	require.Len(t, allJobs, 2)
	require.GreaterOrEqual(t, len(calls), 3)
	for i := 1; i < len(calls); i++ {
		assert.Contains(t, calls[i], "--skip-download", "yt-dlp call %d must never download media", i)
	}

	ep, err := env.driver.Objects().GetBySourceKey(ownerCtx(), youtube.VideoSourceKey(us0419MixedVidID), "")
	require.NoError(t, err)
	assert.Equal(t, us0419PipeYouTube, ep.Pipeline)
	assert.Equal(t, atomDesc, ep.Metadata["show_notes"])
	assert.NotContains(t, ep.RawContent, atomDesc)

	wantLines := []string{
		"Welcome to the systems workshop.",
		"Today we cover local transcripts.",
		"Every quote keeps its timestamp.",
	}
	assert.Equal(t, strings.Join(wantLines, "\n"), ep.RawContent)
	assertUS0419TranscriptSegments(t, ep, wantLines, []int64{0, 3210, 7500})
	assertUS0419TranscriptGraphNodes(t, ep, representation.OriginSidecar, 3)
}

func TestUS0419_CaptionTrackPriorityNoAutoTranslate(t *testing.T) {
	const vttExt = "vtt"
	info := youtube.VideoCaptionInfo{
		ID:       "PrioVid0001",
		Language: us0419LangEN,
		Subtitles: map[string][]youtube.SubtitleFormat{
			us0419LangEN: {{Ext: vttExt, URL: "https://www.youtube.com/api/timedtext?v=PrioVid0001&lang=en&fmt=vtt"}},
			us0419LangFR: {{Ext: vttExt, URL: "https://www.youtube.com/api/timedtext?v=PrioVid0001&lang=fr&fmt=vtt"}},
		},
		AutomaticCaptions: map[string][]youtube.SubtitleFormat{
			us0419LangEN: {{Ext: vttExt, URL: "https://www.youtube.com/api/timedtext?v=PrioVid0001&lang=en&kind=asr&fmt=vtt"}},
			"de":         {{Ext: vttExt, URL: "https://www.youtube.com/api/timedtext?v=PrioVid0001&lang=en&kind=asr&tlang=de&fmt=vtt"}},
		},
	}

	tr, ok := youtube.SelectCaptionTrack(info, "")
	require.True(t, ok)
	assert.Equal(t, youtube.CaptionTrack{Lang: us0419LangEN, Kind: youtube.TrackManual}, tr)

	tr, ok = youtube.SelectCaptionTrack(info, us0419LangFR)
	require.True(t, ok)
	assert.Equal(t, youtube.CaptionTrack{Lang: us0419LangFR, Kind: youtube.TrackManual}, tr)

	tr, ok = youtube.SelectCaptionTrack(info, "de")
	require.True(t, ok)
	assert.Equal(t, youtube.CaptionTrack{Lang: us0419LangEN, Kind: youtube.TrackManual}, tr)

	onlyTranslated := youtube.VideoCaptionInfo{
		ID:       "TransOnly01",
		Language: us0419LangEN,
		AutomaticCaptions: map[string][]youtube.SubtitleFormat{
			us0419LangFR: {{Ext: vttExt, URL: "https://www.youtube.com/api/timedtext?v=TransOnly01&lang=en&kind=asr&tlang=fr&fmt=vtt"}},
		},
	}
	_, ok = youtube.SelectCaptionTrack(onlyTranslated, us0419LangFR)
	assert.False(t, ok, "auto-translated track must never be selected")
}

func TestUS0419_YouTubeNoCaptionsListedNotSkipped(t *testing.T) {
	const videoID = "NoCapVid001"
	const metaJSON = `{"id":"` + videoID + `","title":"Silent Acoustic Session","description":"Instrumental session.","channel_id":"` + us0419ChannelID + `","language":"en","subtitles":{},"automatic_captions":{}}`

	runner := newUS0419YouTubeVTTRunner(t, videoID, metaJSON, "", nil)
	env := startUS0419Env(t, us0419Opts{YouTubeRunner: runner})
	atomSrv := newUS0419YouTubeAtomServer(t, videoID, "Silent Acoustic Session", "Instrumental session.")

	subscribeAndSyncUS0419(t, env, atomSrv.URL, us0419AtomFormat, storage.MediumYouTube, "", 2)

	ep, err := env.driver.Objects().GetBySourceKey(ownerCtx(), youtube.VideoSourceKey(videoID), "")
	require.NoError(t, err)
	assert.Equal(t, "Silent Acoustic Session", ep.Metadata["title"])
	assert.Equal(t, videoID, ep.Metadata["video_id"])
	assert.Equal(t, us0419WatchPrefix+videoID, ep.Source)
	assert.Equal(t, true, ep.Metadata["no_transcript"])
	assert.Equal(t, pipesteps.TranscriptStatusNoTranscript, ep.Metadata[pipesteps.MetaTranscriptStatus])
	assert.Equal(t, pipesteps.TranscriptReasonNoCaptions, ep.Metadata[pipesteps.MetaTranscriptReason])
	assert.Empty(t, ep.RawContent)
	assert.Empty(t, ep.Sections)
	assertUS0419TranscriptGraphNodes(t, ep, "", 0)
}

func TestUS0419_EpisodeSourceKeys(t *testing.T) {
	const feedURL = "https://shows.example.com/feed.xml"
	const guid = "Episode-GUID-Case-42"
	sum := sha256.Sum256([]byte(feedURL + "\n" + guid))
	assert.Equal(t, "rss:"+hex.EncodeToString(sum[:])[:32], pipesteps.RSSSourceKey(feedURL, guid))

	assert.Equal(t, youtube.VideoGUIDPrefix+us0419MixedVidID, pipesteps.YouTubeGUID(us0419MixedVidID))
	assert.Equal(t, youtube.VideoSourceKeyPrefix+us0419MixedVidID, pipesteps.YouTubeSourceKey(us0419MixedVidID))
	assert.NotEqual(t, pipesteps.YouTubeSourceKey(us0419MixedVidID), pipesteps.YouTubeSourceKey(us0419LowerVidID))

	parsedID, ok := youtube.ParseVideoURL("https://youtu.be/" + us0419MixedVidID)
	require.True(t, ok)
	assert.Equal(t, us0419MixedVidID, parsedID)

	const flatJSON = `{"id":"` + us0419ChannelID + `","entries":[{"id":"` + us0419MixedVidID + `","title":"Mixed"},{"id":"` + us0419LowerVidID + `","title":"Lower"}]}`
	ctx := providers.WithCommandRunner(ownerCtx(), newUS0419YouTubeVTTRunner(t, "", flatJSON, "", nil))
	listing, err := youtube.ListBackfill(ctx, us0419ChannelURL, 2)
	require.NoError(t, err)
	require.Len(t, listing.Items, 2)
	assert.Equal(t, youtube.VideoGUIDPrefix+us0419MixedVidID, listing.Items[0].GUID)
	assert.Equal(t, youtube.VideoSourceKeyPrefix+us0419MixedVidID, listing.Items[0].SourceKey)
	assert.Equal(t, youtube.VideoGUIDPrefix+us0419LowerVidID, listing.Items[1].GUID)
	assert.Equal(t, youtube.VideoSourceKeyPrefix+us0419LowerVidID, listing.Items[1].SourceKey)

	const atomXML = `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom" xmlns:yt="http://www.youtube.com/xml/schemas/2015">
  <title>Case Channel</title>
  <entry><id>yt:video:` + us0419MixedVidID + `</id><yt:videoId>` + us0419MixedVidID + `</yt:videoId><title>Mixed</title></entry>
  <entry><id>yt:video:` + us0419LowerVidID + `</id><yt:videoId>` + us0419LowerVidID + `</yt:videoId><title>Lower</title></entry>
</feed>`
	parsed, err := pipesteps.NewFeedParser().Run(ownerCtx(), &storage.KnowledgeObject{RawContent: atomXML})
	require.NoError(t, err)
	atomItems := parsed.Metadata["feed_items"].([]map[string]any)
	require.Len(t, atomItems, 2)
	assert.Equal(t, youtube.VideoGUIDPrefix+us0419MixedVidID, atomItems[0]["guid"])
	assert.Equal(t, youtube.VideoSourceKeyPrefix+us0419MixedVidID, atomItems[0]["source_key"])
	assert.Equal(t, youtube.VideoGUIDPrefix+us0419LowerVidID, atomItems[1]["guid"])
	assert.Equal(t, youtube.VideoSourceKeyPrefix+us0419LowerVidID, atomItems[1]["source_key"])
}

func TestUS0419_KnownEpisodeNotReprocessed(t *testing.T) {
	const epGUID = "ep-known-1"
	audio := us0419AudioBytes()
	env := startUS0419Env(t, us0419Opts{STT: &us0419FakeSTT{wantBytes: audio}})
	pod, feedURL, audioHits := newUS0419PodcastServer(t, us0419LangEN, epGUID, audio)

	now := time.Now().UTC()
	existingObj := &storage.KnowledgeObject{
		ID: "obj-pre-known", Type: "audio", ProfileID: us0419ResearchProfile,
		SourceKey: pipesteps.RSSSourceKey(feedURL, epGUID), TextContent: "Prior transcript.",
		ContentHash: "hash-us0419-known-1", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, env.driver.Objects().Create(ownerCtx(), existingObj))

	res, allJobs := subscribeAndSyncUS0419(t, env, feedURL, us0419FeedFormat, storage.MediumPodcast, us0419ResearchProfile, 1)
	assert.Len(t, allJobs, 1, "known episode must enqueue zero child jobs")
	assert.Equal(t, int32(0), audioHits.Load())
	assert.Equal(t, int32(0), env.stt.calls.Load())

	exists, err := env.driver.FeedItems().ExistsByGUID(ownerCtx(), res.Feed.ID, epGUID)
	require.NoError(t, err)
	assert.True(t, exists)
	colItems, err := env.driver.Collections().ListItems(ownerCtx(), res.Collection.ID, 10, 0)
	require.NoError(t, err)
	require.Len(t, colItems, 1)
	assert.Equal(t, existingObj.ID, colItems[0].ObjectID)

	dedup := pipesteps.NewItemDeduplicator(nil,
		pipesteps.WithDeduplicatorObjects(env.driver.Objects()),
		pipesteps.WithDeduplicatorCollections(env.driver.Collections()),
	)
	out, err := dedup.Run(ownerCtx(), &storage.KnowledgeObject{
		ProfileID: us0419ResearchProfile,
		Metadata: map[string]any{
			"feed_url":   feedURL,
			"feed_items": []map[string]any{{"guid": epGUID, "link": pod.URL + "/episodes/" + epGUID}},
			storageutil.MetadataDataKey: map[string]any{
				storageutil.CollectionDataKey: map[string]any{storageutil.CollectionIDKey: res.Collection.ID},
			},
		},
	})
	require.NoError(t, err)
	assert.Empty(t, out.Metadata["feed_items_new"])
	known := out.Metadata["feed_items_known"].([]map[string]any)
	require.Len(t, known, 1)
	assert.Equal(t, existingObj.ID, known[0]["existing_object_id"])
}

func TestUS0419_PublishedNeverDerivedFromOrder(t *testing.T) {
	const flatNoDates = `{"id":"` + us0419ChannelID + `","channel":"Undated Channel","entries":[{"id":"UndatedVid01","title":"First","timestamp":null,"upload_date":""},{"id":"UndatedVid02","title":"Second","timestamp":null,"upload_date":""}]}`
	const noCapMeta = `{"id":"UndatedVid01","title":"First","subtitles":{},"automatic_captions":{}}`
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{us0419VersionFlag}) {
			return us0419YTDLPVer, "", 0, nil
		}
		if slices.Contains(args, "--flat-playlist") {
			return flatNoDates, "", 0, nil
		}
		return noCapMeta, "", 0, nil
	}
	env := startUS0419Env(t, us0419Opts{YouTubeRunner: runner})
	res, err := env.svc.CreateFeedWithResult(providers.WithCommandRunner(ownerCtx(), runner),
		us0419ChannelURL, "", service.FeedOptions{Episodes: "-2"})
	require.NoError(t, err)
	require.Len(t, res.Matched, 2)
	for i, m := range res.Matched {
		assert.Empty(t, m.Published, "entry %d published must stay empty", i)
	}
	require.NotNil(t, res.Backfill)
	env.drainJobs(t, len(res.Backfill.JobIDs))
	for _, jid := range res.Backfill.JobIDs {
		j, err := env.driver.Jobs().Get(ownerCtx(), jid)
		require.NoError(t, err)
		fi, _ := j.UserData[storageutil.FeedItemDataKey].(map[string]any)
		_, hasPub := fi["published"]
		assert.False(t, hasPub)
	}
}

func TestUS0419_NoLocalSTTFailsLoudly(t *testing.T) {
	env := startUS0419Env(t, us0419Opts{DisableTranscription: true})
	_, err := env.pipes.Get(us0419PipePodcast)
	require.Error(t, err)
	assert.Contains(t, err.Error(), us0419NoSTTText)

	env.enqueueRawJob(t, "job-no-stt", "ingest:feed_item", us0419PipePodcast,
		"https://pod.example/ep1", "https://pod.example/ep1.mp3")
	allJobs := env.drainJobs(t, 1)
	require.Len(t, allJobs, 1)
	assert.Equal(t, storage.JobFailed, allJobs[0].Status)
	assert.Contains(t, allJobs[0].Error, us0419NoSTTText)

	objs, _, err := env.driver.Objects().List(ownerCtx(), storage.ObjectFilter{Status: "all", Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, objs)
}

func TestUS0419_TranscriptPipelinesExtractKnowledge(t *testing.T) {
	allDefs := builtins.Defs()
	wantKnowledge := []string{"doc_language", "entity_extractor", "entity_resolver", "claim_extractor"}
	for _, name := range []string{us0419PipeAudio, us0419PipePodcast, us0419PipeYouTube, us0419PipeSubtitle} {
		def, ok := allDefs[name]
		require.True(t, ok)
		tagIdx := slices.Index(def.Steps, "tagger")
		embIdx := slices.Index(def.Steps, "embedding")
		require.True(t, tagIdx > 0 && embIdx > tagIdx)
		assert.Equal(t, wantKnowledge, def.Steps[tagIdx+1:embIdx])
	}

	audio := us0419AudioBytes()
	pod, _, _ := newUS0419PodcastServer(t, us0419LangEN, "ep-know-01", audio)
	vttPayload := "WEBVTT\nKind: captions\nLanguage: en\n\n" +
		"00:00:00.000 --> 00:00:05.000\n" + us0419ClaimLine1 + "\n\n" +
		"00:00:05.000 --> 00:00:12.000\n" + us0419ClaimQuote + "\n"
	const ytID = "KnowVid0001"
	ytMeta := `{"id":"` + ytID + `","title":"Meridian Release","language":"en","subtitles":{"en":[{"ext":"vtt","url":"https://www.youtube.com/api/timedtext?v=` + ytID + `&lang=en&fmt=vtt"}]}}`

	cases := []struct {
		pipe, jobType, source, payload string
	}{
		{us0419PipeAudio, "ingest:file", "interview.mp3", string(audio)},
		{us0419PipePodcast, "ingest:feed_item", pod.URL + "/audio/ep-know-01.mp3", pod.URL + "/audio/ep-know-01.mp3"},
		{us0419PipeYouTube, "ingest:url", us0419WatchPrefix + ytID, us0419WatchPrefix + ytID},
		{us0419PipeSubtitle, "ingest:document", "/tmp/meridian.vtt", vttPayload},
	}
	for _, tc := range cases {
		t.Run(tc.pipe, func(t *testing.T) {
			env := startUS0419Env(t, us0419Opts{
				WithFakeLLM:   true,
				YouTubeRunner: newUS0419YouTubeVTTRunner(t, ytID, ytMeta, vttPayload, nil),
			})
			env.enqueueRawJob(t, "job-"+strings.ReplaceAll(tc.pipe, ".", "-"), tc.jobType, tc.pipe, tc.source, tc.payload)
			allJobs := env.drainJobs(t, 1)
			require.Equal(t, storage.JobCompleted, allJobs[0].Status, "job failed: %s", allJobs[0].Error)
			assertUS0419KnowledgeExtracted(t, env.driver, tc.pipe)
		})
	}
}

func TestUS0419_UnsubscribeKeepsEpisodes(t *testing.T) {
	audio := us0419AudioBytes()
	env := startUS0419Env(t, us0419Opts{STT: &us0419FakeSTT{wantBytes: audio}})
	_, feedURL, _ := newUS0419PodcastServer(t, us0419LangEN, "ep-unsub-01", audio)

	res, _ := subscribeAndSyncUS0419(t, env, feedURL, us0419FeedFormat, storage.MediumPodcast, "", 2)
	env.rebuildFTS(t)

	ep, err := env.driver.Objects().GetBySourceKey(ownerCtx(), pipesteps.RSSSourceKey(res.Feed.URL, "ep-unsub-01"), "")
	require.NoError(t, err)
	beforeRes, err := env.svc.Find(ownerCtx(), service.FindRequest{Query: "Meridian", Mode: service.FindModeFTS, Limit: 10}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.NotEmpty(t, beforeRes.Objects)

	resp, body := doUS0419JSON(t, gohttp.MethodDelete, env.URL+"/api/v1/feeds/"+res.Feed.ID, nil)
	require.Equal(t, gohttp.StatusNoContent, resp.StatusCode, string(body))

	_, err = env.driver.Collections().Get(ownerCtx(), res.Collection.ID)
	assert.ErrorIs(t, err, storage.ErrNotFound)
	_, err = env.driver.Collections().GetByFeed(ownerCtx(), res.Feed.ID)
	assert.ErrorIs(t, err, storage.ErrNotFound)
	items, err := env.driver.Collections().ListItems(ownerCtx(), res.Collection.ID, 10, 0)
	require.NoError(t, err)
	assert.Empty(t, items)

	kept, err := env.driver.Objects().Get(ownerCtx(), ep.ID)
	require.NoError(t, err)
	assert.Equal(t, ep.ID, kept.ID)

	afterRes, err := env.svc.Find(ownerCtx(), service.FindRequest{Query: "Meridian", Mode: service.FindModeFTS, Limit: 10}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(afterRes.Objects, func(o *storage.KnowledgeObject) bool {
		return o != nil && o.ID == ep.ID
	}))
}
