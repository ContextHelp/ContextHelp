package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func doJSONReq(t *testing.T, method, url, body string) (*http.Response, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != "" {
		buf.WriteString(body)
	}
	req, err := http.NewRequest(method, url, &buf)
	require.NoError(t, err)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	var raw bytes.Buffer
	_, err = raw.ReadFrom(resp.Body)
	require.NoError(t, err)
	return resp, raw.Bytes()
}

func TestCreateFeedWithSettingsAndProfile(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds",
		`{"url":"https://example.com/pod.xml","profile":"research","medium":"podcast","settings":{"pipeline":"text.short","language":"fr-CA"}}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	var out struct {
		ID         string              `json:"id"`
		URL        string              `json:"url"`
		Collection *storage.Collection `json:"collection"`
	}
	require.NoError(t, json.Unmarshal(body, &out))
	assert.NotEmpty(t, out.ID)
	require.NotNil(t, out.Collection)
	assert.Equal(t, out.ID, out.Collection.FeedID)
	assert.Equal(t, "research", out.Collection.ProfileID)
	assert.Equal(t, storage.MediumPodcast, out.Collection.Medium)
	assert.Equal(t, storage.CollectionSettings{Pipeline: "text.short", Language: "fr-CA"}, out.Collection.Settings)
}

func TestCreateFeedRejectsInvalidSettings(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	for _, payload := range []string{
		`{"url":"https://example.com/a.xml","settings":{"pipeline":"no.such.pipe"}}`,
		`{"url":"https://example.com/a.xml","settings":{"language":"english"}}`,
		`{"url":"https://example.com/a.xml","settings":{"engine":"none"}}`,
		`{"url":"https://example.com/a.xml","settings":{"shard_limit":10}}`,
		`{"url":"https://example.com/a.xml","settings":{"transcript":"local"}}`,
	} {
		resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/feeds", payload)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "payload=%s body=%s", payload, string(body))
	}

	feeds, err := ts.svc.ListFeeds(ownerCtx(), storage.FeedFilter{})
	require.NoError(t, err)
	assert.Empty(t, feeds, "rejected settings must leave no feed behind")
}

func TestPatchFeedSettings(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	feed, err := ts.svc.CreateFeed(ownerCtx(), "https://example.com/rss.xml", "rss")
	require.NoError(t, err)

	resp, body := doJSONReq(t, http.MethodPatch, ts.URL+"/api/v1/feeds/"+feed.ID+"/settings",
		`{"pipeline":"text.short","language":"de"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var out feedSettingsResponse
	require.NoError(t, json.Unmarshal(body, &out))
	assert.Equal(t, feed.ID, out.FeedID)
	assert.Equal(t, storage.CollectionSettings{Pipeline: "text.short", Language: "de"}, out.Settings)

	// Clear pipeline while keeping language.
	resp, body = doJSONReq(t, http.MethodPatch, ts.URL+"/api/v1/feeds/"+feed.ID+"/settings", `{"pipeline":""}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	out = feedSettingsResponse{}
	require.NoError(t, json.Unmarshal(body, &out))
	assert.Equal(t, storage.CollectionSettings{Language: "de"}, out.Settings)

	// Empty patch, unknown field, and missing feed are rejected.
	resp, _ = doJSONReq(t, http.MethodPatch, ts.URL+"/api/v1/feeds/"+feed.ID+"/settings", `{}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp, _ = doJSONReq(t, http.MethodPatch, ts.URL+"/api/v1/feeds/"+feed.ID+"/settings", `{"notebook":true}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp, _ = doJSONReq(t, http.MethodPatch, ts.URL+"/api/v1/feeds/feed_missing/settings", `{"language":"en"}`)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}
