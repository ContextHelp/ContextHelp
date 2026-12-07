package http

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestFeedCreateAndSyncEpisodesDryRunHTTP(t *testing.T) {
	const flatJSON = `{
		"id": "UCSHZKyawb77ixDdsGog4iWA",
		"channel": "Sleep Channel",
		"channel_id": "UCSHZKyawb77ixDdsGog4iWA",
		"entries": [
			{"id": "VidAAA00001", "url": "https://www.youtube.com/watch?v=VidAAA00001", "title": "Sleep Architecture Deep Dive", "timestamp": null},
			{"id": "VidBBB00002", "url": "https://www.youtube.com/watch?v=VidBBB00002", "title": "Other Topic", "timestamp": null}
		]
	}`

	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "--flat-playlist") {
			return flatJSON, "", 0, nil
		}
		if slices.Contains(args, "--print") {
			if args[len(args)-1] == "https://www.youtube.com/watch?v=VidAAA00001" {
				return "20250512\n", "", 0, nil
			}
			return "20250401\n", "", 0, nil
		}
		return "", "", 1, assert.AnError
	}
	ts := newTestServerBundleWithRunner(t, runner)
	defer ts.Close()

	// Invalid episodes spec (ambiguous MM-DD-YYYY) fails loudly with 400 and creates no feed.
	resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
		`{"url":"https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA","episodes":"05-12-2025"}`)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))

	// Dry-run create returns 200 with matched episodes, transcript notice, and zero DB writes.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
		`{"url":"https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA","episodes":"\"sleep architecture\"","dry_run":true}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	var dryOut struct {
		DryRun                bool                   `json:"dry_run"`
		Matched               []service.EpisodeMatch `json:"matched"`
		TranscriptUnavailable bool                   `json:"transcript_unavailable"`
		Note                  string                 `json:"note"`
	}
	require.NoError(t, json.Unmarshal(body, &dryOut))
	assert.True(t, dryOut.DryRun)
	require.Len(t, dryOut.Matched, 1)
	assert.Equal(t, "youtube:VidAAA00001", dryOut.Matched[0].SourceKey)
	assert.True(t, dryOut.TranscriptUnavailable)
	assert.NotEmpty(t, dryOut.Note)

	feeds, err := ts.svc.ListFeeds(ownerCtx(), storage.FeedFilter{})
	require.NoError(t, err)
	assert.Empty(t, feeds)

	// Live create without episodes creates the feed without backfilling.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
		`{"url":"https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	var created storage.Feed
	require.NoError(t, json.Unmarshal(body, &created))

	// POST /api/v1/feeds/{id}/sync with episodes + dry_run returns 200 and reports date_lookups.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds/"+created.ID+"/sync",
		`{"episodes":"2025-05-12","dry_run":true}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	var syncDry service.FeedSyncResult
	require.NoError(t, json.Unmarshal(body, &syncDry))
	assert.True(t, syncDry.DryRun)
	assert.Equal(t, 2, syncDry.DateLookups)
	require.Len(t, syncDry.Matched, 1)
	assert.Equal(t, "youtube:VidAAA00001", syncDry.Matched[0].SourceKey)

	// Backward compatibility: POST /api/v1/feeds/{id}/sync with empty body still returns 202 with job_id.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/feeds/"+created.ID+"/sync", nil)
	syncResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer syncResp.Body.Close()
	assert.Equal(t, http.StatusAccepted, syncResp.StatusCode)
	var plain map[string]string
	require.NoError(t, json.NewDecoder(syncResp.Body).Decode(&plain))
	assert.NotEmpty(t, plain["job_id"])
}

func TestAnalyzeWithCollectionAndYouTubeNormalizationHTTP(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	// Create selection collection.
	resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections",
		`{"name":"Sleep-Notes","medium":"youtube"}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	var col storage.Collection
	require.NoError(t, json.Unmarshal(body, &col))

	// Analyze with folded collection name normalizes YouTube URL and enqueues job.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/analyze",
		`{"content":"https://youtu.be/AbCdEf12345","type":"url","collection":"sleep_notes"}`)
	require.Equal(t, http.StatusAccepted, resp.StatusCode, string(body))
	var out service.AnalyzeResult
	require.NoError(t, json.Unmarshal(body, &out))
	require.NotEmpty(t, out.JobID)

	job, err := ts.driver.Jobs().Get(ownerCtx(), out.JobID)
	require.NoError(t, err)
	assert.Equal(t, "youtube:AbCdEf12345", job.UserSourceKey)
	assert.Equal(t, "youtube.captions", job.Pipeline)

	// Close (non-exact) collection name on REST API refuses with 404 naming suggestion.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/analyze",
		`{"content":"https://youtu.be/AbCdEf12345","type":"url","collection":"slep-notes"}`)
	require.Equal(t, http.StatusNotFound, resp.StatusCode, string(body))
	assert.Contains(t, string(body), "Sleep-Notes")

	// Ambiguous collection name returns 409 listing all matches.
	_, _ = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections", `{"name":"Focus Alpha"}`)
	_, _ = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections", `{"name":"Focus Beta"}`)
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/analyze",
		`{"content":"https://youtu.be/AbCdEf12345","type":"url","collection":"focus"}`)
	require.Equal(t, http.StatusConflict, resp.StatusCode, string(body))
	assert.Contains(t, string(body), "Focus Alpha")
	assert.Contains(t, string(body), "Focus Beta")
}
