package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

func newTestServerBundleWithRunner(t *testing.T, runner providers.CommandRunner) *testServerBundle {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	q := jobs.NewQueue(driver.Jobs())
	pipes := builtins.Registry()
	engine := search.NewEngine(driver)
	svc := service.New(driver, q, pipes, engine, "", nil)
	router := NewRouter(svc, false, nil)
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := providers.WithCommandRunner(r.Context(), runner)
		router.ServeHTTP(w, r.WithContext(ctx))
	})
	return &testServerBundle{
		Server: httptest.NewServer(wrapped),
		svc:    svc,
		driver: driver,
	}
}

func TestCreateFeedResolvesYouTubeChannelURL(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
		`{"url":"https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	var out struct {
		ID         string                       `json:"id"`
		URL        string                       `json:"url"`
		Format     string                       `json:"format"`
		Collection *storage.Collection          `json:"collection"`
		Backfill   *service.FeedBackfillSummary `json:"backfill"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	assert.Equal(t, "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA", out.URL)
	assert.Equal(t, "atom", out.Format)
	require.NotNil(t, out.Collection)
	assert.Equal(t, storage.MediumYouTube, out.Collection.Medium)
	assert.Nil(t, out.Backfill)
}

func TestCreateFeedBackfillValidation(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for _, payload := range []string{
		`{"url":"https://www.youtube.com/channel/UC1","backfill":-1}`,
		`{"url":"https://example.com/rss.xml","backfill":5}`,
	} {
		resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds", payload)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "payload=%s body=%s", payload, string(body))
	}

	feeds, err := ts.svc.ListFeeds(ownerCtx(), storage.FeedFilter{})
	require.NoError(t, err)
	assert.Empty(t, feeds)
}

func TestCreateFeedYouTubeBackfillAndPreDedup(t *testing.T) {
	const flatJSON = `{
		"id": "UCSHZKyawb77ixDdsGog4iWA",
		"channel": "Lex Fridman",
		"channel_id": "UCSHZKyawb77ixDdsGog4iWA",
		"entries": [
			{"id": "AbCdEf12345", "url": "https://www.youtube.com/watch?v=AbCdEf12345", "title": "First", "duration": 100, "timestamp": null},
			{"id": "abcdef12345", "url": "https://www.youtube.com/watch?v=abcdef12345", "title": "Second", "duration": 200, "timestamp": null}
		]
	}`

	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.15\n", "", 0, nil
		}
		return flatJSON, "", 0, nil
	}
	ts := newTestServerBundleWithRunner(t, runner)
	defer ts.Close()

	now := time.Now()
	require.NoError(t, ts.driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID:        "obj_pre_yt",
		Type:      "url",
		Status:    storage.ObjectStatusActive,
		ProfileID: "work",
		SourceKey: "youtube:AbCdEf12345",
		CreatedAt: now,
		UpdatedAt: now,
	}))

	resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
		`{"url":"https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA","profile":"work","backfill":2}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	var out struct {
		ID       string                       `json:"id"`
		URL      string                       `json:"url"`
		Backfill *service.FeedBackfillSummary `json:"backfill"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	assert.Equal(t, "https://www.youtube.com/feeds/videos.xml?channel_id=UCSHZKyawb77ixDdsGog4iWA", out.URL)
	require.NotNil(t, out.Backfill)
	assert.Equal(t, 2, out.Backfill.Total)
	assert.Equal(t, 1, out.Backfill.Enqueued)
	assert.Equal(t, 1, out.Backfill.Deduplicated)
}

func TestCreateFeedYouTubeYTDLPErrorMapping(t *testing.T) {
	t.Run("outdated yt-dlp maps to 503", func(t *testing.T) {
		runner := func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
			return "2026.10.01\n", "", 0, nil
		}
		ts := newTestServerBundleWithRunner(t, runner)
		defer ts.Close()

		resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
			`{"url":"https://www.youtube.com/channel/UC1","backfill":2}`)
		require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode, string(body))
		assert.Contains(t, string(body), youtube.MinYTDLPVersion)
	})

	t.Run("404 channel maps to 404 without raw stderr", func(t *testing.T) {
		const stderrMarker = "unfiltered-stderr-detail"
		runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
			if slices.Equal(args, []string{"--version"}) {
				return "2026.11.15\n", "", 0, nil
			}
			return "null\n", "ERROR: HTTP Error 404: Not Found " + stderrMarker, 1, errors.New("exit status 1")
		}
		ts := newTestServerBundleWithRunner(t, runner)
		defer ts.Close()

		resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
			`{"url":"https://www.youtube.com/@nonexistent","backfill":2}`)
		require.Equal(t, http.StatusNotFound, resp.StatusCode, string(body))
		assert.NotContains(t, string(body), stderrMarker)
	})
}
