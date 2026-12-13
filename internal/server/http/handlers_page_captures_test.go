package http

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A selection body's anchor rides on the job; page and element bodies
// take none.
func TestCaptureSelection_AnchorOnJob(t *testing.T) {
	job := postedJob(t, "/api/v1/capture/selection", map[string]any{
		"url": "https://example.com/s", "selection": "the retry budget resets", "pipeline": "text.short",
		"anchor": map[string]any{"exact": "the retry budget resets", "prefix": "requests. ", "suffix": " whenever"},
	})
	assert.Equal(t, storage.QuoteAnchor{Exact: "the retry budget resets", Prefix: "requests. ", Suffix: " whenever"}, job.UserAnchor)
}

// An anchor outside the shape or the limits is 400 INVALID_REQUEST
// naming the anchor; nothing is enqueued.
func TestCaptureSelection_InvalidAnchorIsBadRequest(t *testing.T) {
	for name, anchor := range map[string]any{
		"no exact":    map[string]any{"prefix": "p"},
		"long exact":  map[string]any{"exact": strings.Repeat("x", storage.MaxAnchorExactBytes+1)},
		"long suffix": map[string]any{"exact": "x", "suffix": strings.Repeat("s", 65)},
		"empty":       map[string]any{},
	} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			code, resp := postCapture(t, ts, "/api/v1/capture/selection", map[string]any{
				"url": "https://example.com/s", "selection": "selected", "pipeline": "text.short", "anchor": anchor,
			})
			require.Equal(t, http.StatusBadRequest, code, "%v", resp)
			raw, _ := json.Marshal(resp)
			assert.Contains(t, string(raw), "anchor")
			jobs, _, err := ts.svc.Store(ownerCtx()).Jobs().List(ownerCtx(), storage.JobFilter{Limit: 10})
			require.NoError(t, err)
			assert.Empty(t, jobs)
		})
	}
}

type pageCapturesBody struct {
	Data []map[string]json.RawMessage `json:"data"`
	// Total counts data; Truncated reports highlights past the cap.
	Total     int  `json:"total"`
	Truncated bool `json:"truncated"`
}

func getPageCaptures(t *testing.T, ts *testServerBundle, query string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(ts.URL + "/api/v1/captures?" + query)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, body
}

// The owner's lookup returns that page's highlights only, oldest first,
// with anchor, note, created_at, stance and stance history; it records
// no search history and says so.
func TestPageCaptures_Owner(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const page = "https://example.com/post?id=7"
	objs := ts.svc.Store(ownerCtx()).Objects()
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	mk := func(id, source string, offset time.Duration, anchored bool) {
		t.Helper()
		o := &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: "quote " + id, Source: source, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, InboxNote: "why " + id, CreatedAt: at.Add(offset), UpdatedAt: at.Add(offset),
		}
		if anchored {
			storage.QuoteAnchor{Exact: "quote " + id, Prefix: "p ", Suffix: " s"}.SetOn(&o.Metadata)
		}
		require.NoError(t, objs.Create(ownerCtx(), o))
	}
	mk("hl-b", page, 2*time.Minute, true)
	mk("hl-a", page, time.Minute, true)
	mk("plain", page, 0, false)
	mk("elsewhere", "https://example.com/other", 0, true)
	_, err := objs.SetStance(ownerCtx(), "hl-a", storage.StanceUpdate{Next: storage.StancePtr(storage.StanceLeanAgree), By: "prn_owner", At: at.Add(time.Hour)})
	require.NoError(t, err)

	for _, q := range []string{"source=" + url.QueryEscape(page) + "&kind=selection&history=false", "source=" + url.QueryEscape(page)} {
		resp, body := getPageCaptures(t, ts, q)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		assert.Equal(t, "off", resp.Header.Get(HeaderSearchHistory))
		var got pageCapturesBody
		require.NoError(t, json.Unmarshal(body, &got), string(body))
		require.Len(t, got.Data, 2, string(body))
		assert.Equal(t, 2, got.Total)
		assert.False(t, got.Truncated)

		first := got.Data[0]
		assert.JSONEq(t, `"hl-a"`, string(first["object_id"]))
		assert.JSONEq(t, `{"exact":"quote hl-a","prefix":"p ","suffix":" s"}`, string(first["anchor"]))
		assert.JSONEq(t, `"why hl-a"`, string(first["note"]))
		assert.JSONEq(t, `"2026-11-03T09:01:00Z"`, string(first["created_at"]))
		assert.JSONEq(t, `"lean-agree"`, string(first["stance"]))
		var hist []storage.StanceChange
		require.NoError(t, json.Unmarshal(first["stance_history"], &hist))
		require.Len(t, hist, 1)
		assert.Equal(t, storage.StanceLeanAgree, *hist[0].Next)

		second := got.Data[1]
		assert.JSONEq(t, `"hl-b"`, string(second["object_id"]))
		assert.JSONEq(t, `null`, string(second["stance"]), "the owner always gets the stance key")
		assert.JSONEq(t, `[]`, string(second["stance_history"]))
	}

	resp, body := getPageCaptures(t, ts, "source="+url.QueryEscape("https://example.com/none"))
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.JSONEq(t, `{"data":[],"total":0,"truncated":false}`, string(body))
}

// A selection posted from a tab URL with tracking keys and a fragment
// keeps that URL as its source and is keyed <canonical>#sel:<hash>; the
// lookup by the canonical URL finds it through the key. A key of another
// page sharing the prefix is not matched.
func TestPageCaptures_FindsSelectionByItsKey(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	const raw = "https://Example.com/post/?utm_source=feed&id=7#comments"
	const canonical = "https://example.com/post?id=7"
	post := func(key, quote string) string {
		t.Helper()
		code, resp := postCapture(t, ts, "/api/v1/capture/selection", map[string]any{
			"url": raw, "source_key": key, "title": "A post", "selection": quote, "pipeline": "text.short",
			"anchor": map[string]any{"exact": quote, "prefix": "", "suffix": ""},
		})
		require.Equal(t, http.StatusAccepted, code, "%v", resp)
		done := runWorkerUntilDone(t, ts, resp["job_id"])
		require.Equal(t, storage.JobCompleted, done.Status, done.Error)
		return done.ResultID
	}
	sel := post(canonical+"#sel:0123456789abcdef", "a quote")
	post("https://example.com/post?id=77#sel:fedcba9876543210", "another page")

	resp, body := getPageCaptures(t, ts, "source="+url.QueryEscape(canonical)+"&kind=selection&history=false")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var got pageCapturesBody
	require.NoError(t, json.Unmarshal(body, &got), string(body))
	require.Len(t, got.Data, 1, string(body))
	assert.JSONEq(t, `"`+sel+`"`, string(got.Data[0]["object_id"]))
	assert.JSONEq(t, `{"exact":"a quote","prefix":"","suffix":""}`, string(got.Data[0]["anchor"]))
}

// source is required and bounded; kind is selection only; history is a
// boolean.
func TestPageCaptures_BadParams(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	for q, param := range map[string]string{
		"":        "source",
		"source=": "source",
		"source=" + strings.Repeat("u", maxPageSourceBytes+1): "source",
		"source=https://e.com/&kind=page":                     "kind",
		"source=https://e.com/&history=nope":                  "history",
	} {
		resp, body := getPageCaptures(t, ts, q)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode, "%q: %s", q, body)
		var env ErrorEnvelope
		require.NoError(t, json.Unmarshal(body, &env), string(body))
		assert.Equal(t, CodeInvalidParam, env.Error.Code, q)
		assert.Equal(t, param, env.Error.Details["param"], q)
	}
}
