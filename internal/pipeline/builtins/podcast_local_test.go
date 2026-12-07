package builtins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// fakeLocalSTT is a deterministic in-process local transcription provider for
// hermetic podcast.local E2E tests. It reads the materialized media path to
// prove audio came through BlobStore -> pipeline.MediaPath.
type fakeLocalSTT struct {
	wantBytes []byte
	calls     atomic.Int32
	lastLang  string
	lastPath  string
}

func (f *fakeLocalSTT) Name() string { return "whisper-local-fake" }

func (f *fakeLocalSTT) Transcribe(_ context.Context, audioPath string, opts providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	f.calls.Add(1)
	f.lastLang = opts.Language
	f.lastPath = audioPath

	got, err := os.ReadFile(audioPath)
	if err != nil {
		return nil, fmt.Errorf("read materialized audio: %w", err)
	}
	if !bytes.Equal(got, f.wantBytes) {
		return nil, fmt.Errorf("audio bytes mismatch: got %d bytes, want %d", len(got), len(f.wantBytes))
	}
	return &providers.TranscriptResult{
		FullText: "Bienvenue au café des sciences. Aujourd'hui on parle de systèmes distribués.",
		Segments: []providers.TranscriptSegment{
			{StartTime: 0, EndTime: 5 * time.Second, Text: "Bienvenue au café des sciences."},
			{StartTime: 5 * time.Second, EndTime: 14 * time.Second, Text: "Aujourd'hui on parle de systèmes distribués."},
		},
		DetectedLanguage: opts.Language,
		Confidence:       0.95,
	}, nil
}

func TestPodcastLocalFeedSyncE2E(t *testing.T) {
	audioPayload := append([]byte("ID3\x03\x00\x00"), bytes.Repeat([]byte("podcast-audio-frame"), 32)...)
	srv, audioHits := newPodcastFeedServer(t, audioPayload)

	driver := storageutil.NewTestDriver(t)
	embReg, feed, col := seedPodcastFeedFixtures(t, driver, srv.URL+"/feed.xml")

	stt := &fakeLocalSTT{wantBytes: audioPayload}
	pipes, err := ConfiguredRegistryWithOpts(BuildOpts{
		Factory:           providers.NewFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "stub"}}, nil),
		Transcription:     stt,
		BlobStore:         driver.Blobs(),
		EnclosureMaxBytes: config.DefaultFeedsEnclosureMaxBytes,
		FeedItems:         driver.FeedItems(),
		Objects:           driver.Objects(),
		Collections:       driver.Collections(),
		Models:            embReg,
		Resolver:          wiringResolver(t),
		Embeddings:        driver.Embeddings(),
		FetchGuard:        safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}}),
	})
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	q := jobs.NewQueue(driver.Jobs())
	pool := jobs.NewWorkerPool(q, pipes, driver, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: time.Minute, MaxRetries: 1, MaxHops: 5,
	})

	// 1) First sync: downloads enclosure, stores blob, transcribes with language="fr",
	// persists timed segment map, links feed_items + collection_items.
	enqueuePodcastFeedSync(t, q, "sync-1", feed, col, "fr")
	drain(t, pool, driver.Jobs())
	ep := assertFirstPodcastSync(t, driver, feed, col, audioHits, stt)

	// 2) Pre-seed an already-ingested episode object (simulating a one-off
	// capture before subscribing to the feed) and sync a second feed URL whose
	// item hashes to that same source_key, exercising profile-scoped
	// Objects().GetBySourceKey pre-dedup + linking with zero duplicate job.
	preseededURL := srv.URL + "/feed-preseeded.xml"
	preseededObj := &storage.KnowledgeObject{
		ID:          "obj-preseeded",
		Type:        "audio",
		ProfileID:   "research",
		SourceKey:   steps.RSSSourceKey(preseededURL, "ep-dist-01"),
		TextContent: "Previously captured episode transcript.",
		ContentHash: "hash-preseeded-ep-dist-01",
		Status:      storage.ObjectStatusActive,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	if err := driver.Objects().Create(context.Background(), preseededObj); err != nil {
		t.Fatalf("create preseeded object: %v", err)
	}
	assertMirrorPodcastSyncPreDedup(t, driver, q, pool, preseededURL, audioHits, stt, preseededObj.ID)
	_ = ep
}

func newPodcastFeedServer(t *testing.T, audioPayload []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var audioHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed.xml", "/feed-preseeded.xml":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Science Cast</title>
    <language>en</language>
    <item>
      <guid>ep-dist-01</guid>
      <title>Distributed Systems Deep Dive</title>
      <link>%s/episodes/ep-dist-01</link>
      <description>&lt;p&gt;HTML show notes that must stay in metadata.&lt;/p&gt;</description>
      <enclosure url="%s/audio/ep-dist-01.mp3" type="audio/mpeg" length="%d"/>
    </item>
  </channel>
</rss>`, srv.URL, srv.URL, len(audioPayload))
		case "/audio/ep-dist-01.mp3":
			audioHits.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(audioPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &audioHits
}

func seedPodcastFeedFixtures(t *testing.T, driver storage.StorageDriver, feedURL string) (embeddings.ModelSource, *storage.Feed, *storage.Collection) {
	t.Helper()
	ctx := context.Background()

	// Register embedding models so the embedding step runs cleanly.
	embReg, err := registry.ForDriver(driver)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range wiringModels() {
		if err := embReg.Register(ctx, m, m.IsDefault); err != nil {
			t.Fatal(err)
		}
		if err := driver.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)); err != nil {
			t.Fatal(err)
		}
	}

	// Create feed + feed collection with profile and language override.
	feed := &storage.Feed{
		ID:        "feed_pod01",
		URL:       feedURL,
		Format:    "rss",
		Status:    "active",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := driver.Feeds().Create(ctx, feed); err != nil {
		t.Fatal(err)
	}
	col := &storage.Collection{
		ID:        "col_pod01",
		ProfileID: "research",
		Kind:      storage.CollectionKindFeed,
		Name:      "Science Cast",
		Medium:    storage.MediumPodcast,
		FeedID:    feed.ID,
		Settings:  storage.CollectionSettings{Language: "fr"},
	}
	if err := driver.Collections().CreateFeedCollection(ctx, col); err != nil {
		t.Fatal(err)
	}
	return embReg, feed, col
}

func enqueuePodcastFeedSync(t *testing.T, q *jobs.Queue, jobID string, feed *storage.Feed, col *storage.Collection, lang string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	payload, enc := jobs.Payload(feed.URL)
	colData := map[string]any{
		storageutil.CollectionIDKey:     col.ID,
		storageutil.CollectionFeedIDKey: feed.ID,
	}
	if lang != "" {
		colData[storageutil.CollectionLanguageKey] = lang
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

func assertAllJobsCompleted(t *testing.T, driver storage.StorageDriver, wantCount int) {
	t.Helper()
	allJobs, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(allJobs) != wantCount {
		t.Fatalf("expected %d jobs, got %d", wantCount, len(allJobs))
	}
	for _, j := range allJobs {
		if j.Status != storage.JobCompleted {
			t.Fatalf("job %s (%s) status=%s err=%q", j.ID, j.Pipeline, j.Status, j.Error)
		}
	}
}

func assertFirstPodcastSync(t *testing.T, driver storage.StorageDriver, feed *storage.Feed, col *storage.Collection, audioHits *atomic.Int32, stt *fakeLocalSTT) *storage.KnowledgeObject {
	t.Helper()
	assertAllJobsCompleted(t, driver, 2)

	if audioHits.Load() != 1 {
		t.Errorf("audio download hits = %d, want 1", audioHits.Load())
	}
	if stt.calls.Load() != 1 {
		t.Errorf("STT calls = %d, want 1", stt.calls.Load())
	}
	if stt.lastLang != "fr" {
		t.Errorf("STT received language = %q, want fr", stt.lastLang)
	}

	wantKey := steps.RSSSourceKey(feed.URL, "ep-dist-01")
	ep, err := driver.Objects().GetBySourceKey(context.Background(), wantKey, col.ProfileID)
	if err != nil || ep == nil {
		t.Fatalf("episode lookup by source_key %q in profile %q: obj=%v err=%v", wantKey, col.ProfileID, ep, err)
	}
	if ep.Pipeline != "podcast.local" {
		t.Errorf("episode pipeline = %q, want podcast.local", ep.Pipeline)
	}
	if strings.Contains(ep.RawContent, "HTML show notes") || strings.Contains(ep.TextContent, "HTML show notes") {
		t.Errorf("show notes leaked into transcript body: raw=%q text=%q", ep.RawContent, ep.TextContent)
	}
	if !strings.Contains(ep.RawContent, "Bienvenue au café des sciences.") {
		t.Errorf("transcript missing from RawContent: %q", ep.RawContent)
	}
	if sn, _ := ep.Metadata["show_notes"].(string); !strings.Contains(sn, "HTML show notes") {
		t.Errorf("show_notes missing from metadata: %v", ep.Metadata["show_notes"])
	}
	if _, hasOrig := blob.OriginalOf(ep); !hasOrig {
		t.Error("expected content-addressed audio original attached to episode")
	}

	assertTranscriptSegments(t, ep)
	assertPodcastMembership(t, driver, feed.ID, col.ID, ep.ID)
	return ep
}

func assertTranscriptSegments(t *testing.T, ep *storage.KnowledgeObject) {
	t.Helper()
	rawSegs, ok := ep.Metadata[steps.MetaTranscriptSegments].([]any)
	if !ok || len(rawSegs) != 2 {
		t.Fatalf("transcript_segments = %#v, want 2 entries", ep.Metadata[steps.MetaTranscriptSegments])
	}
	runes := []rune(ep.RawContent)
	seg1 := rawSegs[1].(map[string]any)
	sr := int(seg1["start_rune"].(float64))
	er := int(seg1["end_rune"].(float64))
	if got := string(runes[sr:er]); got != "Aujourd'hui on parle de systèmes distribués." {
		t.Errorf("second segment runes[%d:%d] = %q", sr, er, got)
	}
	if ms := int64(seg1["start_ms"].(float64)); ms != 5000 {
		t.Errorf("second segment start_ms = %d, want 5000", ms)
	}
}

func assertPodcastMembership(t *testing.T, driver storage.StorageDriver, feedID, colID, objectID string) {
	t.Helper()
	ctx := context.Background()
	exists, err := driver.FeedItems().ExistsByGUID(ctx, feedID, "ep-dist-01")
	if err != nil || !exists {
		t.Fatalf("expected feed_items row for ep-dist-01 (exists=%v err=%v)", exists, err)
	}
	colItems, err := driver.Collections().ListItems(ctx, colID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(colItems) != 1 || colItems[0].ObjectID != objectID || colItems[0].ItemKey != "ep-dist-01" || !colItems[0].Home {
		t.Fatalf("collection_items = %+v, want 1 home item linking %s", colItems, objectID)
	}
}

func assertMirrorPodcastSyncPreDedup(
	t *testing.T,
	driver storage.StorageDriver,
	q *jobs.Queue,
	pool *jobs.WorkerPool,
	feedURL string,
	audioHits *atomic.Int32,
	stt *fakeLocalSTT,
	existingObjID string,
) {
	t.Helper()
	ctx := context.Background()
	feed2 := &storage.Feed{
		ID:        "feed_pod02",
		URL:       feedURL,
		Format:    "rss",
		Status:    "active",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := driver.Feeds().Create(ctx, feed2); err != nil {
		t.Fatal(err)
	}
	col2 := &storage.Collection{
		ID:        "col_pod02",
		ProfileID: "research",
		Kind:      storage.CollectionKindFeed,
		Name:      "Science Cast Mirror",
		Medium:    storage.MediumPodcast,
		FeedID:    feed2.ID,
	}
	if err := driver.Collections().CreateFeedCollection(ctx, col2); err != nil {
		t.Fatal(err)
	}

	enqueuePodcastFeedSync(t, q, "sync-2", feed2, col2, "")
	drain(t, pool, driver.Jobs())

	allJobs2, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	// Only sync-2 was added; zero duplicate podcast.local job enqueued!
	if len(allJobs2) != 3 {
		t.Fatalf("expected 3 total jobs (no duplicate episode job), got %d", len(allJobs2))
	}
	if audioHits.Load() != 1 || stt.calls.Load() != 1 {
		t.Errorf("pre-dedup re-downloaded or re-transcribed: audioHits=%d sttCalls=%d", audioHits.Load(), stt.calls.Load())
	}
	if ok, err := driver.FeedItems().ExistsByGUID(ctx, feed2.ID, "ep-dist-01"); err != nil || !ok {
		t.Errorf("expected feed_items linked for feed2 (ok=%v err=%v)", ok, err)
	}
	col2Items, err := driver.Collections().ListItems(ctx, col2.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(col2Items) != 1 || col2Items[0].ObjectID != existingObjID || !col2Items[0].Home {
		t.Fatalf("col2 items = %+v, want link to existing object %s", col2Items, existingObjID)
	}
}

func TestPodcastLocalMissingTranscriptionBackendFailsVisibly(t *testing.T) {
	// Registry with no local transcription backend.
	reg, err := ConfiguredRegistryWithOpts(BuildOpts{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = reg.Get("podcast.local")
	if err == nil {
		t.Fatal("expected podcast.local to be unavailable without local transcription backend")
	}
	if !strings.Contains(err.Error(), "no local transcription backend") {
		t.Errorf("unavailable error = %q, want %q", err.Error(), "no local transcription backend")
	}

	// Executing a podcast.local job via WorkerPool fails permanently with the
	// actionable message (never silently skipped, never falling back to show notes).
	driver := storageutil.NewTestDriver(t)
	q := jobs.NewQueue(driver.Jobs())
	now := time.Now().Truncate(time.Second)
	payload, enc := jobs.Payload("https://pod.example/ep1.mp3")
	if err := q.Enqueue(context.Background(), &storage.Job{
		ID:              "pod-no-stt",
		Type:            "ingest:feed_item",
		Status:          storage.JobPending,
		Payload:         payload,
		PayloadEncoding: enc,
		Pipeline:        "podcast.local",
		Source:          "https://pod.example/ep1",
		UserData: map[string]any{
			storageutil.FeedItemDataKey: map[string]any{
				"show_notes": "<p>Must never become RawContent</p>",
			},
		},
		MaxRetries: 3,
		CreatedAt:  now,
		UpdatedAt:  now,
	}); err != nil {
		t.Fatal(err)
	}

	pool := jobs.NewWorkerPool(q, reg, driver, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: time.Minute, MaxRetries: 3, MaxHops: 5,
	})
	drain(t, pool, driver.Jobs())

	got, err := q.Get(context.Background(), "pod-no-stt")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != storage.JobFailed {
		t.Fatalf("job status = %s, want failed", got.Status)
	}
	if !strings.Contains(got.Error, "no local transcription backend") {
		t.Errorf("job error = %q, want substring %q", got.Error, "no local transcription backend")
	}
	objs, _, err := driver.Objects().List(context.Background(), storage.ObjectFilter{Status: "all", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 0 {
		t.Errorf("expected 0 stored objects on missing STT backend, got %d", len(objs))
	}
}

func TestPodcastLocalWiresFetchGuardAndEnclosureMaxBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(bytes.Repeat([]byte("a"), 256))
	}))
	defer srv.Close()

	stt := &fakeLocalSTT{wantBytes: bytes.Repeat([]byte("a"), 256)}

	// Default FetchGuard blocks loopback.
	factory := providers.NewFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "stub"}}, nil)
	regDefault, err := ConfiguredRegistryWithOpts(BuildOpts{Factory: factory, Transcription: stt})
	if err != nil {
		t.Fatal(err)
	}
	pipeDefault, err := regDefault.Get("podcast.local")
	if err != nil {
		t.Fatal(err)
	}
	_, err = pipeDefault.Steps[0].Run(context.Background(), &storage.KnowledgeObject{
		ID:         "ep-guard",
		RawContent: srv.URL + "/ep.mp3",
	})
	if !errors.Is(err, safefetch.ErrBlocked) {
		t.Fatalf("default FetchGuard err = %v, want safefetch.ErrBlocked", err)
	}

	// Wired EnclosureMaxBytes rejects payloads larger than the configured limit.
	guard := safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}})
	regCap, err := ConfiguredRegistryWithOpts(BuildOpts{
		Factory:           factory,
		Transcription:     stt,
		FetchGuard:        guard,
		EnclosureMaxBytes: 64,
	})
	if err != nil {
		t.Fatal(err)
	}
	pipeCap, err := regCap.Get("podcast.local")
	if err != nil {
		t.Fatal(err)
	}
	_, err = pipeCap.Steps[0].Run(context.Background(), &storage.KnowledgeObject{
		ID:         "ep-cap",
		RawContent: srv.URL + "/ep.mp3",
	})
	if err == nil || !strings.Contains(err.Error(), "enclosure_max_bytes") {
		t.Fatalf("EnclosureMaxBytes err = %v, want enclosure_max_bytes error", err)
	}
}
