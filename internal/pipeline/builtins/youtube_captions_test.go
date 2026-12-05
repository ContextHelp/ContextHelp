package builtins

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

const youtubeRollingFrenchVTT = `WEBVTT
Kind: captions
Language: fr

00:00:00.000 --> 00:00:04.200 align:start position:0%
Bienvenue<00:00:01.000><c> au</c><00:00:02.000><c> café</c><00:00:03.000><c> des</c><00:00:03.500><c> systèmes.</c>

00:00:04.200 --> 00:00:09.500 align:start position:0%
Bienvenue au café des systèmes.
Nous<00:00:05.000><c> étudions</c><00:00:06.500><c> les</c><00:00:07.500><c> transcriptions</c><00:00:08.500><c> locales.</c>

00:00:09.500 --> 00:00:14.000 align:start position:0%
Nous étudions les transcriptions locales.
Chaque<00:00:10.500><c> citation</c><00:00:12.000><c> garde</c><00:00:13.000><c> son</c><00:00:13.500><c> horodatage.</c>
`

func newYouTubeAtomServer(t *testing.T, videoID, channelID, title, description string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/feeds/videos.xml" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns:media="http://search.yahoo.com/mrss/" xmlns="http://www.w3.org/2005/Atom">
  <title>Systems Channel</title>
  <entry>
    <id>yt:video:%s</id>
    <yt:videoId>%s</yt:videoId>
    <yt:channelId>%s</yt:channelId>
    <title>%s</title>
    <link rel="alternate" href="https://www.youtube.com/watch?v=%s"/>
    <published>2026-11-20T12:00:00+00:00</published>
    <media:group>
      <media:title>%s</media:title>
      <media:thumbnail url="https://i3.ytimg.com/vi/%s/hqdefault.jpg" width="480" height="360"/>
      <media:description>%s</media:description>
    </media:group>
  </entry>
</feed>`, videoID, videoID, channelID, title, videoID, title, videoID, description)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func seedYouTubeFeedFixtures(t *testing.T, driver storage.StorageDriver, feedID, colID, feedURL, lang string) (*storage.Feed, *storage.Collection) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	feed := &storage.Feed{
		ID:        feedID,
		URL:       feedURL,
		Format:    "atom",
		Status:    storage.FeedStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := driver.Feeds().Create(ctx, feed); err != nil {
		t.Fatal(err)
	}
	col := &storage.Collection{
		ID:        colID,
		ProfileID: "research",
		Kind:      storage.CollectionKindFeed,
		Name:      "Systems Channel",
		Medium:    storage.MediumYouTube,
		FeedID:    feed.ID,
		Settings:  storage.CollectionSettings{Language: lang},
	}
	if err := driver.Collections().CreateFeedCollection(ctx, col); err != nil {
		t.Fatal(err)
	}
	return feed, col
}

func enqueueYouTubeFeedSync(t *testing.T, q *jobs.Queue, jobID string, feed *storage.Feed, col *storage.Collection) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	payload, enc := jobs.Payload(feed.URL)
	colData := map[string]any{
		storageutil.CollectionIDKey:     col.ID,
		storageutil.CollectionFeedIDKey: feed.ID,
		storageutil.CollectionMediumKey: col.Medium,
	}
	if col.Settings.Language != "" {
		colData[storageutil.CollectionLanguageKey] = col.Settings.Language
	}
	j := &storage.Job{
		ID:              jobID,
		Type:            "ingest:url",
		Status:          storage.JobPending,
		Payload:         payload,
		PayloadEncoding: enc,
		Pipeline:        "feed.sync",
		Source:          "feed:" + feed.ID,
		UserProfile:     col.ProfileID,
		UserData: map[string]any{
			storageutil.CollectionDataKey: colData,
		},
		MaxRetries: 1,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := q.Enqueue(context.Background(), j); err != nil {
		t.Fatalf("enqueue %s: %v", jobID, err)
	}
}

func newYouTubeTestPool(t *testing.T, driver storage.StorageDriver, runner providers.CommandRunner) (*jobs.Queue, *jobs.WorkerPool) {
	t.Helper()
	// Note: zero Transcription / STT provider is configured; youtube.captions
	// must build and execute cleanly without local STT.
	pipes, err := ConfiguredRegistryWithOpts(BuildOpts{
		YouTubeRunner: runner,
		FeedItems:     driver.FeedItems(),
		Objects:       driver.Objects(),
		Collections:   driver.Collections(),
		FetchGuard:    safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}}),
	})
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}
	q := jobs.NewQueue(driver.Jobs())
	pool := jobs.NewWorkerPool(q, pipes, driver, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: time.Minute, MaxRetries: 1, MaxHops: 5,
	})
	return q, pool
}

func TestUS0419_YouTubeCaptionsBecomeTimedTranscript(t *testing.T) {
	const (
		videoID   = "AbCdEf12345"
		channelID = "UCSHZKyawb77ixDdsGog4iWA"
		showNotes = "Episode show notes from Atom media:description."
		metaJSON  = `{
			"id": "AbCdEf12345",
			"title": "Distributed Transcripts",
			"description": "Fallback yt-dlp description.",
			"channel_id": "UCSHZKyawb77ixDdsGog4iWA",
			"channel": "Systems Channel",
			"language": "en",
			"duration": 900,
			"subtitles": {
				"fr": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=fr&fmt=vtt"}],
				"en": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&fmt=vtt"}]
			},
			"automatic_captions": {
				"en": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&kind=asr&fmt=vtt"}],
				"fr": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&kind=asr&tlang=fr&fmt=vtt"}]
			}
		}`
	)

	srv := newYouTubeAtomServer(t, videoID, channelID, "Distributed Transcripts", showNotes)
	driver := storageutil.NewTestDriver(t)
	feed, col := seedYouTubeFeedFixtures(t, driver, "feed_yt01", "col_yt01", srv.URL+"/feeds/videos.xml", "fr")

	var mu sync.Mutex
	var calls [][]string
	runner := func(_ context.Context, name string, args ...string) (string, string, int, error) {
		mu.Lock()
		calls = append(calls, append([]string{name}, args...))
		mu.Unlock()
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return metaJSON, "", 0, nil
		}
		if idx := slices.Index(args, "-o"); idx >= 0 && idx+1 < len(args) {
			dir := filepath.Dir(args[idx+1])
			if err := os.WriteFile(filepath.Join(dir, videoID+".fr.vtt"), []byte(youtubeRollingFrenchVTT), 0o600); err != nil {
				return "", err.Error(), 1, err
			}
		}
		return "", "", 0, nil
	}

	q, pool := newYouTubeTestPool(t, driver, runner)
	enqueueYouTubeFeedSync(t, q, "yt-sync-1", feed, col)
	drain(t, pool, driver.Jobs())

	assertAllJobsCompleted(t, driver, 2)

	// Confirm every yt-dlp metadata/caption invocation enforced --skip-download.
	mu.Lock()
	gotCalls := slices.Clone(calls)
	mu.Unlock()
	if len(gotCalls) != 3 {
		t.Fatalf("yt-dlp calls = %d, want 3: %v", len(gotCalls), gotCalls)
	}
	for i := 1; i < len(gotCalls); i++ {
		if !slices.Contains(gotCalls[i], "--skip-download") {
			t.Errorf("call %d missing --skip-download: %v", i, gotCalls[i])
		}
	}

	ep, err := driver.Objects().GetBySourceKey(context.Background(), youtube.VideoSourceKey(videoID), col.ProfileID)
	if err != nil || ep == nil {
		t.Fatalf("lookup by source_key %q: obj=%v err=%v", youtube.VideoSourceKey(videoID), ep, err)
	}
	assertTimedYouTubeEpisode(t, ep, showNotes)
	assertYouTubeMembership(t, driver, feed.ID, col.ID, youtube.VideoGUID(videoID), ep.ID)
}

func assertTimedYouTubeEpisode(t *testing.T, ep *storage.KnowledgeObject, showNotes string) {
	t.Helper()
	if ep.Pipeline != "youtube.captions" {
		t.Errorf("pipeline = %q, want youtube.captions", ep.Pipeline)
	}
	if ep.Type != "video" {
		t.Errorf("type = %q, want video", ep.Type)
	}
	wantLines := []string{
		"Bienvenue au café des systèmes.",
		"Nous étudions les transcriptions locales.",
		"Chaque citation garde son horodatage.",
	}
	if ep.RawContent != strings.Join(wantLines, "\n") {
		t.Fatalf("RawContent = %q, want deduplicated rolling cues %q", ep.RawContent, strings.Join(wantLines, "\n"))
	}
	if strings.Contains(ep.RawContent, showNotes) || strings.Contains(ep.TextContent, showNotes) {
		t.Errorf("show notes leaked into transcript body: raw=%q", ep.RawContent)
	}
	if ep.Metadata["show_notes"] != showNotes {
		t.Errorf("show_notes metadata = %v, want %q", ep.Metadata["show_notes"], showNotes)
	}
	if ep.Metadata["caption_track_lang"] != "fr" || ep.Metadata["caption_track_kind"] != string(youtube.TrackManual) {
		t.Errorf("track metadata = lang:%v kind:%v, want manual fr", ep.Metadata["caption_track_lang"], ep.Metadata["caption_track_kind"])
	}

	// Verify origin: sidecar transcript nodes and rune-offset segment map.
	var sidecarCount int
	if ep.Graph != nil {
		for _, n := range ep.Graph.Nodes {
			if m, ok := representation.MetaOf(n); ok && m.Kind == representation.Transcript {
				if m.Origin != representation.OriginSidecar {
					t.Errorf("transcript node %s origin = %q, want sidecar", n.ID, m.Origin)
				}
				sidecarCount++
			}
		}
	}
	if sidecarCount != 3 {
		t.Errorf("sidecar transcript nodes = %d, want 3", sidecarCount)
	}

	rawSegs, ok := ep.Metadata[steps.MetaTranscriptSegments].([]any)
	if !ok || len(rawSegs) != 3 {
		t.Fatalf("transcript_segments = %#v, want 3 entries", ep.Metadata[steps.MetaTranscriptSegments])
	}
	runes := []rune(ep.RawContent)
	seg1 := rawSegs[1].(map[string]any)
	sr := int(seg1["start_rune"].(float64))
	er := int(seg1["end_rune"].(float64))
	if got := string(runes[sr:er]); got != wantLines[1] {
		t.Errorf("segment 1 runes[%d:%d] = %q, want %q", sr, er, got, wantLines[1])
	}
	if ms := int64(seg1["start_ms"].(float64)); ms != 4200 {
		t.Errorf("segment 1 start_ms = %d, want 4200", ms)
	}
}

func assertYouTubeMembership(t *testing.T, driver storage.StorageDriver, feedID, colID, guid, objectID string) {
	t.Helper()
	ctx := context.Background()
	exists, err := driver.FeedItems().ExistsByGUID(ctx, feedID, guid)
	if err != nil || !exists {
		t.Fatalf("expected feed_items row for %s (exists=%v err=%v)", guid, exists, err)
	}
	items, err := driver.Collections().ListItems(ctx, colID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ObjectID != objectID || items[0].ItemKey != guid || !items[0].Home {
		t.Fatalf("collection_items = %+v, want 1 home item linking %s", items, objectID)
	}
}

func TestUS0419_YouTubeEpisodeWithoutCaptionsListedNotSkipped(t *testing.T) {
	const (
		videoID   = "NoCap987654"
		channelID = "UCnocap01"
		showNotes = "Instrumental recording show notes that must stay metadata only."
		metaJSON  = `{
			"id": "NoCap987654",
			"title": "Instrumental Session",
			"description": "Instrumental recording show notes that must stay metadata only.",
			"channel_id": "UCnocap01",
			"channel": "Systems Channel",
			"language": "en",
			"subtitles": {},
			"automatic_captions": {}
		}`
	)

	srv := newYouTubeAtomServer(t, videoID, channelID, "Instrumental Session", showNotes)
	driver := storageutil.NewTestDriver(t)
	feed, col := seedYouTubeFeedFixtures(t, driver, "feed_yt02", "col_yt02", srv.URL+"/feeds/videos.xml", "")

	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return metaJSON, "", 0, nil
	}

	q, pool := newYouTubeTestPool(t, driver, runner)
	enqueueYouTubeFeedSync(t, q, "yt-sync-nocap", feed, col)
	drain(t, pool, driver.Jobs())

	assertAllJobsCompleted(t, driver, 2)

	ep, err := driver.Objects().GetBySourceKey(context.Background(), youtube.VideoSourceKey(videoID), col.ProfileID)
	if err != nil || ep == nil {
		t.Fatalf("caption-less episode must be persisted and discoverable by source_key: obj=%v err=%v", ep, err)
	}
	if ep.Pipeline != "youtube.captions" || ep.Type != "video" {
		t.Errorf("pipeline=%q type=%q, want youtube.captions/video", ep.Pipeline, ep.Type)
	}
	if ep.RawContent != "" || ep.TextContent != "" {
		t.Errorf("caption-less episode must have empty transcript body, got raw=%q text=%q", ep.RawContent, ep.TextContent)
	}
	if len(ep.Sections) != 0 {
		t.Errorf("caption-less episode must have 0 time-coded sections, got %d", len(ep.Sections))
	}
	if ep.Graph != nil && representation.HasContent(ep.Graph) {
		t.Errorf("caption-less episode must have zero transcript graph nodes")
	}
	if ep.Metadata[steps.MetaTranscriptStatus] != steps.TranscriptStatusNoTranscript {
		t.Errorf("transcript_status = %v, want no_transcript", ep.Metadata[steps.MetaTranscriptStatus])
	}
	if ep.Metadata[steps.MetaTranscriptReason] != steps.TranscriptReasonNoCaptions {
		t.Errorf("transcript_reason = %v, want no_captions", ep.Metadata[steps.MetaTranscriptReason])
	}
	if ep.Metadata["no_transcript"] != true {
		t.Errorf("no_transcript = %v, want true", ep.Metadata["no_transcript"])
	}
	if ep.Metadata["title"] != "Instrumental Session" || ep.Metadata["video_id"] != videoID || ep.Metadata["channel_id"] != channelID {
		t.Errorf("metadata missing video identity: %+v", ep.Metadata)
	}
	if ep.Metadata["description"] != showNotes || ep.Metadata["show_notes"] != showNotes {
		t.Errorf("description/show_notes not preserved in metadata: %+v", ep.Metadata)
	}

	assertYouTubeMembership(t, driver, feed.ID, col.ID, youtube.VideoGUID(videoID), ep.ID)
}
