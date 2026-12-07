package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	gohttp "net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	pipesteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const us0420PodcastRSS = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>Neuroscience Weekly</title>
    <language>en-US</language>
    <item>
      <guid>nw-ep-3</guid>
      <title>Episode 3: Deep Sleep</title>
      <link>http://example.invalid/ep3</link>
      <description>Sleep protocols.</description>
      <pubDate>Mon, 12 May 2025 10:00:00 +0000</pubDate>
      <enclosure url="%s/ep3.mp3" type="audio/mpeg" length="1024"/>
    </item>
    <item>
      <guid>nw-ep-2</guid>
      <title>Episode 2: Focus</title>
      <link>http://example.invalid/ep2</link>
      <description>Focus habits.</description>
      <pubDate>Mon, 05 May 2025 10:00:00 +0000</pubDate>
      <enclosure url="%s/ep2.mp3" type="audio/mpeg" length="1024"/>
    </item>
    <item>
      <guid>nw-ep-1</guid>
      <title>Episode 1: Foundations</title>
      <link>http://example.invalid/ep1</link>
      <description>Introductory episode.</description>
      <pubDate>Sat, 01 Mar 2025 10:00:00 +0000</pubDate>
      <enclosure url="%s/ep1.mp3" type="audio/mpeg" length="1024"/>
    </item>
  </channel>
</rss>`

func startUS0420PodcastServer(t *testing.T) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(gohttp.HandlerFunc(func(w gohttp.ResponseWriter, r *gohttp.Request) {
		switch r.URL.Path {
		case "/rss":
			w.Header().Set("Content-Type", "application/rss+xml")
			_, _ = fmt.Fprintf(w, us0420PodcastRSS, srv.URL, srv.URL, srv.URL)
		default:
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3-fake-audio-payload"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

type noopTranscribeStep struct {
	pipeline.BaseContract
}

func (s *noopTranscribeStep) Name() string { return "noop_transcribe" }
func (s *noopTranscribeStep) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	draft.Type = "url"
	draft.RawContent = "Transcribed episode text."
	return draft, nil
}

func doUS0420JSON(t *testing.T, method, target string, payload any) (*gohttp.Response, []byte) {
	t.Helper()
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		require.NoError(t, err)
		body = bytes.NewReader(b)
	}
	req, err := gohttp.NewRequest(method, target, body)
	require.NoError(t, err)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := gohttp.DefaultClient.Do(req)
	require.NoError(t, err)
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	_ = resp.Body.Close()
	return resp, raw
}

func TestUS0420_SubscribeNoAutoBackfill(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)
	pod := startUS0420PodcastServer(t)

	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/feeds", map[string]any{
		"url":    pod.URL + "/rss",
		"format": "rss",
		"medium": storage.MediumPodcast,
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode, string(body))

	var out struct {
		ID         string                       `json:"id"`
		Collection *storage.Collection          `json:"collection"`
		Backfill   *service.FeedBackfillSummary `json:"backfill"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	require.NotNil(t, out.Collection)
	assert.Equal(t, storage.CollectionKindFeed, out.Collection.Kind)
	assert.Nil(t, out.Backfill)

	jobsList, _, err := env.driver.Jobs().List(ownerCtx(), storage.JobFilter{})
	require.NoError(t, err)
	assert.Empty(t, jobsList, "subscribing without --episodes must not auto-ingest back-catalog")
}

func TestUS0420_SelectiveEpisodesBackfillSpec(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)
	pod := startUS0420PodcastServer(t)

	env.svc.Pipes.Upsert("podcast.local", &pipeline.Pipeline{
		PipelineName: "podcast.local",
		Steps:        []pipeline.PipelineStep{&noopTranscribeStep{}},
	})

	// Invalid spec fails loudly before creating feed or enqueueing anything.
	resp, _ := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/feeds", map[string]any{
		"url":      pod.URL + "/rss",
		"format":   "rss",
		"episodes": "05-12-2025",
	})
	assert.Equal(t, gohttp.StatusBadRequest, resp.StatusCode)

	// Selective subscribe with latest:1 enqueues only episode 3.
	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/feeds", map[string]any{
		"url":      pod.URL + "/rss",
		"format":   "rss",
		"medium":   storage.MediumPodcast,
		"episodes": "latest:1",
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode, string(body))

	var created struct {
		ID       string                       `json:"id"`
		Backfill *service.FeedBackfillSummary `json:"backfill"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.NotNil(t, created.Backfill)
	assert.Equal(t, 1, created.Backfill.Enqueued)
	require.Len(t, created.Backfill.JobIDs, 1)
	waitForJob(t, env.URL, created.Backfill.JobIDs[0], storage.JobCompleted)

	// Selective sync with 1-based range 2-3 enqueues episodes 2 and 1 (2 jobs).
	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/feeds/"+created.ID+"/sync", map[string]any{
		"episodes": "2-3",
	})
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode, string(body))

	var syncOut service.FeedSyncResult
	require.NoError(t, json.Unmarshal(body, &syncOut))
	assert.Equal(t, 2, syncOut.Enqueued)
	assert.Equal(t, 0, syncOut.Deduplicated)
}

func TestUS0420_YouTubeBackfillCaseEmptyDates(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	const flatJSON = `{
		"id": "UCSHZKyawb77ixDdsGog4iWA",
		"channel": "Case Test Channel",
		"channel_id": "UCSHZKyawb77ixDdsGog4iWA",
		"entries": [
			{"id": "AbCdEf12345", "url": "https://www.youtube.com/watch?v=AbCdEf12345", "title": "Mixed Case", "timestamp": null},
			{"id": "abcdef12345", "url": "https://www.youtube.com/watch?v=abcdef12345", "title": "Lower Case", "timestamp": null}
		]
	}`
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return flatJSON, "", 0, nil
	}
	ctx := providers.WithCommandRunner(ownerCtx(), runner)

	res, err := env.svc.CreateFeedWithResult(ctx, "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA", "", service.FeedOptions{
		Episodes: "-2",
	})
	require.NoError(t, err)
	require.NotNil(t, res.Backfill)
	assert.Equal(t, 2, res.Backfill.Enqueued)
	require.Len(t, res.Matched, 2)
	assert.Equal(t, "yt:video:AbCdEf12345", res.Matched[0].GUID)
	assert.Equal(t, "youtube:AbCdEf12345", res.Matched[0].SourceKey)
	assert.Empty(t, res.Matched[0].Published)
	assert.Equal(t, "yt:video:abcdef12345", res.Matched[1].GUID)
	assert.Equal(t, "youtube:abcdef12345", res.Matched[1].SourceKey)
	assert.Empty(t, res.Matched[1].Published)
}

func TestUS0420_OneOffYouTubeURLNormalization(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	env.svc.Pipes.Upsert("youtube.captions", &pipeline.Pipeline{
		PipelineName: "youtube.captions",
		Steps:        []pipeline.PipelineStep{&noopTranscribeStep{}},
	})

	urls := []string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ",
		"https://www.youtube.com/embed/dQw4w9WgXcQ",
	}

	var firstObjID string
	for i, rawURL := range urls {
		resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/analyze", map[string]any{
			"content": rawURL,
			"type":    "url",
		})
		require.Equal(t, gohttp.StatusAccepted, resp.StatusCode, string(body))
		var out service.AnalyzeResult
		require.NoError(t, json.Unmarshal(body, &out))
		require.NotEmpty(t, out.JobID)
		job := waitForJob(t, env.URL, out.JobID, storage.JobCompleted)
		assert.Equal(t, "youtube:dQw4w9WgXcQ", job.UserSourceKey)
		if i == 0 {
			firstObjID = job.ResultID
		} else {
			assert.Equal(t, firstObjID, job.ResultID, "all URL variants must resolve to one canonical object")
		}
	}

	feeds, err := env.svc.ListFeeds(ownerCtx(), storage.FeedFilter{})
	require.NoError(t, err)
	assert.Empty(t, feeds, "one-off YouTube capture must not create a feed")
}

func TestUS0420_OneOffRSSEpisodeCapture(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)
	pod := startUS0420PodcastServer(t)

	env.svc.Pipes.Upsert("podcast.local", &pipeline.Pipeline{
		PipelineName: "podcast.local",
		Steps:        []pipeline.PipelineStep{&noopTranscribeStep{}},
	})

	epURL := pod.URL + "/ep3.mp3"
	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/analyze", map[string]any{
		"content": epURL,
		"type":    "url",
	})
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode, string(body))
	var out service.AnalyzeResult
	require.NoError(t, json.Unmarshal(body, &out))
	job := waitForJob(t, env.URL, out.JobID, storage.JobCompleted)
	assert.Equal(t, "podcast.local", job.Pipeline)
	assert.Equal(t, pipesteps.RSSURLSourceKey(epURL), job.UserSourceKey)

	// Subscribing later and syncing the feed deduplicates against the one-off object with zero duplicate job.
	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/feeds", map[string]any{
		"url":      pod.URL + "/rss",
		"format":   "rss",
		"medium":   storage.MediumPodcast,
		"episodes": "latest:1",
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode, string(body))
	var created struct {
		Backfill *service.FeedBackfillSummary `json:"backfill"`
	}
	require.NoError(t, json.Unmarshal(body, &created))
	require.NotNil(t, created.Backfill)
	assert.Equal(t, 0, created.Backfill.Enqueued, "subsequent feed sync must deduplicate against one-off capture")
	assert.Equal(t, 1, created.Backfill.Deduplicated)
}

func TestUS0420_CreateListShowSelection(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections", map[string]any{
		"name":     "sleep-research",
		"medium":   storage.MediumPodcast,
		"profile":  "work",
		"settings": map[string]string{"language": "en"},
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode, string(body))
	var col storage.Collection
	require.NoError(t, json.Unmarshal(body, &col))
	assert.Equal(t, storage.CollectionKindSelection, col.Kind)
	assert.Equal(t, "work", col.ProfileID)
	assert.Equal(t, "en", col.Settings.Language)

	resp, body = doUS0420JSON(t, gohttp.MethodGet, env.URL+"/api/v1/collections?profile=work&kind=selection", nil)
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(body))
	assert.Contains(t, string(body), col.ID)

	resp, body = doUS0420JSON(t, gohttp.MethodGet, env.URL+"/api/v1/collections/"+col.ID, nil)
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(body))
	assert.Contains(t, string(body), "sleep-research")
}

func TestUS0420_AddItemsUniqueItemKey(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	now := time.Now()
	for _, id := range []string{"obj_u1", "obj_u2"} {
		require.NoError(t, env.driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: id, Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
		}))
	}
	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections", map[string]any{"name": "UniqueKeys"})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode)
	var col storage.Collection
	require.NoError(t, json.Unmarshal(body, &col))

	resp, _ = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections/"+col.ID+"/items", map[string]any{
		"object_id": "obj_u1", "item_key": "youtube:SameKey1234",
	})
	assert.Equal(t, gohttp.StatusCreated, resp.StatusCode)

	resp, _ = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections/"+col.ID+"/items", map[string]any{
		"object_id": "obj_u2", "item_key": "youtube:SameKey1234",
	})
	assert.Equal(t, gohttp.StatusConflict, resp.StatusCode)
}

func TestUS0420_SecondCollectionReusesEpisode(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	env.svc.Pipes.Upsert("youtube.captions", &pipeline.Pipeline{
		PipelineName: "youtube.captions",
		Steps:        []pipeline.PipelineStep{&noopTranscribeStep{}},
	})

	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections", map[string]any{"name": "First Pick"})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode)
	var col1 storage.Collection
	require.NoError(t, json.Unmarshal(body, &col1))

	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections", map[string]any{"name": "Second Pick"})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode)
	var col2 storage.Collection
	require.NoError(t, json.Unmarshal(body, &col2))

	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/analyze", map[string]any{
		"content":    "https://youtu.be/ReuseVid001",
		"type":       "url",
		"collection": col1.ID,
	})
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode)
	var first service.AnalyzeResult
	require.NoError(t, json.Unmarshal(body, &first))
	job := waitForJob(t, env.URL, first.JobID, storage.JobCompleted)

	// Adding the same URL to col2 links the existing object directly with ZERO new job.
	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/analyze", map[string]any{
		"content":    "https://www.youtube.com/watch?v=ReuseVid001",
		"type":       "url",
		"collection": "second_pick",
	})
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode, string(body))
	var second service.AnalyzeResult
	require.NoError(t, json.Unmarshal(body, &second))
	assert.Empty(t, second.JobID, "second collection must reuse episode without queueing a job")
	assert.Equal(t, job.ResultID, second.ObjectID)

	items2, err := env.svc.ListCollectionItems(ownerCtx(), col2.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, items2, 1)
	assert.Equal(t, job.ResultID, items2[0].ObjectID)
}

func TestUS0420_HomeCollectionOwnsSettings(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	env.svc.Pipes.Upsert("youtube.captions", &pipeline.Pipeline{
		PipelineName: "youtube.captions",
		Steps:        []pipeline.PipelineStep{&noopTranscribeStep{}},
	})

	resp, body := doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections", map[string]any{
		"name":     "Home Sel",
		"settings": map[string]string{"language": "fr"},
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode)
	var homeCol storage.Collection
	require.NoError(t, json.Unmarshal(body, &homeCol))

	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/collections", map[string]any{
		"name":     "Secondary Sel",
		"settings": map[string]string{"language": "de"},
	})
	require.Equal(t, gohttp.StatusCreated, resp.StatusCode)
	var secCol storage.Collection
	require.NoError(t, json.Unmarshal(body, &secCol))

	resp, body = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/analyze", map[string]any{
		"content":    "https://youtu.be/HomeSet0001",
		"type":       "url",
		"collection": homeCol.ID,
	})
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode)
	var first service.AnalyzeResult
	require.NoError(t, json.Unmarshal(body, &first))
	job := waitForJob(t, env.URL, first.JobID, storage.JobCompleted)

	colData, _ := job.UserData[storageutil.CollectionDataKey].(map[string]any)
	assert.Equal(t, "fr", colData[storageutil.CollectionLanguageKey])

	// Link into secondary collection — Home must stay false on secondary.
	resp, _ = doUS0420JSON(t, gohttp.MethodPost, env.URL+"/api/v1/analyze", map[string]any{
		"content":    "https://youtu.be/HomeSet0001",
		"type":       "url",
		"collection": secCol.ID,
	})
	require.Equal(t, gohttp.StatusAccepted, resp.StatusCode)

	homeItems, err := env.svc.ListCollectionItems(ownerCtx(), homeCol.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, homeItems, 1)
	assert.True(t, homeItems[0].Home)

	secItems, err := env.svc.ListCollectionItems(ownerCtx(), secCol.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, secItems, 1)
	assert.False(t, secItems[0].Home)
}

func TestUS0420_RemoveItemPreservesObject(t *testing.T) {
	env := startTestEnv(t)
	defer env.stop(t)

	now := time.Now()
	require.NoError(t, env.driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "obj_keep_rm", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
	}))
	col1, err := env.svc.CreateCollection(ownerCtx(), service.CollectionSpec{Kind: storage.CollectionKindSelection, Name: "C1"})
	require.NoError(t, err)
	col2, err := env.svc.CreateCollection(ownerCtx(), service.CollectionSpec{Kind: storage.CollectionKindSelection, Name: "C2"})
	require.NoError(t, err)

	_, err = env.svc.AddCollectionItem(ownerCtx(), &storage.CollectionItem{CollectionID: col1.ID, ObjectID: "obj_keep_rm", ItemKey: "k1", Home: true})
	require.NoError(t, err)
	_, err = env.svc.AddCollectionItem(ownerCtx(), &storage.CollectionItem{CollectionID: col2.ID, ObjectID: "obj_keep_rm", ItemKey: "k1"})
	require.NoError(t, err)

	resp, _ := doUS0420JSON(t, gohttp.MethodDelete, env.URL+"/api/v1/collections/"+col1.ID+"/items/"+url.PathEscape("k1"), nil)
	assert.Equal(t, gohttp.StatusNoContent, resp.StatusCode)

	_, err = env.driver.Objects().Get(ownerCtx(), "obj_keep_rm")
	require.NoError(t, err, "removing item from collection must preserve the object")
	items2, err := env.svc.ListCollectionItems(ownerCtx(), col2.ID, 0, 0)
	require.NoError(t, err)
	assert.Len(t, items2, 1, "membership in other collections must remain intact")
}

func TestUS0420_DeleteCollectionAndBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "ctxt.db")
	drv, err := sqlite.New(dbPath, storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	require.NoError(t, drv.Init(ownerCtx()))

	now := time.Now()
	require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "obj_bk1", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
	}))
	keepCol := &storage.Collection{
		ID: "col_keep", Kind: storage.CollectionKindSelection, Name: "Keep",
		Settings: storage.CollectionSettings{Language: "en"},
	}
	dropCol := &storage.Collection{ID: "col_drop", Kind: storage.CollectionKindSelection, Name: "Drop"}
	require.NoError(t, drv.Collections().Create(ownerCtx(), keepCol))
	require.NoError(t, drv.Collections().Create(ownerCtx(), dropCol))
	_, err = drv.Collections().AddItem(ownerCtx(), &storage.CollectionItem{CollectionID: "col_keep", ObjectID: "obj_bk1", ItemKey: "youtube:BkVid000001", Home: true})
	require.NoError(t, err)
	_, err = drv.Collections().AddItem(ownerCtx(), &storage.CollectionItem{CollectionID: "col_drop", ObjectID: "obj_bk1", ItemKey: "youtube:BkVid000001"})
	require.NoError(t, err)

	// Delete dropCol; object and keepCol remain intact.
	require.NoError(t, drv.Collections().Delete(ownerCtx(), "col_drop"))
	_, err = drv.Objects().Get(ownerCtx(), "obj_bk1")
	require.NoError(t, err)
	require.NoError(t, drv.Close(ownerCtx()))

	res, err := service.Backup(ownerCtx(), service.BackupOpts{DBPath: dbPath, OutputDir: filepath.Join(dir, "out")})
	require.NoError(t, err)

	restoredPath := extractUS0420BackupDB(t, res.Path, filepath.Join(dir, "restored.db"))
	db, err := sql.Open("sqlite3", restoredPath)
	require.NoError(t, err)
	defer db.Close()

	var colCount, itemCount int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM collections`).Scan(&colCount))
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM collection_items`).Scan(&itemCount))
	assert.Equal(t, 1, colCount)
	assert.Equal(t, 1, itemCount)
}

func extractUS0420BackupDB(t *testing.T, archive, dst string) string {
	t.Helper()
	f, err := os.Open(archive)
	require.NoError(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			t.Fatal("ctxt-backup/ctxt.db not in archive")
		}
		require.NoError(t, err)
		if h.Name != "ctxt-backup/ctxt.db" {
			continue
		}
		out, err := os.Create(dst)
		require.NoError(t, err)
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		require.NoError(t, copyErr)
		require.NoError(t, closeErr)
		return dst
	}
}
