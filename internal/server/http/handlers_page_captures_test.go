package http

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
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
	// Total counts data; Cursor (next_cursor), null on the last page,
	// fetches the next page.
	Total  int     `json:"total"`
	Cursor *string `json:"next_cursor"`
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
		assert.Nil(t, got.Cursor, string(body))
		assert.Contains(t, string(body), `"next_cursor":null`, "the last page: next_cursor null")
		assert.NotContains(t, string(body), `"truncated"`)
		assert.NotContains(t, string(body), `"cursor"`, "next_cursor only, no alias")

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
	assert.JSONEq(t, `{"data":[],"total":0,"next_cursor":null,"set_note":"","set_note_version":0}`, string(body))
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
		"source=" + strings.Repeat("u", service.MaxPageSourceBytes+1): "source",
		"source=https://e.com/&kind=page":                             "kind",
		"source=https://e.com/&history=nope":                          "history",
		"source=https://e.com/&cursor=not-a-cursor":                   "cursor",
	} {
		resp, body := getPageCaptures(t, ts, q)
		require.Equal(t, http.StatusBadRequest, resp.StatusCode, "%q: %s", q, body)
		var env ErrorEnvelope
		require.NoError(t, json.Unmarshal(body, &env), string(body))
		assert.Equal(t, CodeInvalidParam, env.Error.Code, q)
		assert.Equal(t, param, env.Error.Details["param"], q)
	}
}

// pagedEnv stores, for page, MaxPageHighlights+1 note highlights a
// second apart and, after them, two contact highlights; viewer's grant
// shows notes only.
func pagedEnv(t *testing.T, ts *testServerBundle, page string) sharing.Viewer {
	t.Helper()
	objs := ts.svc.Store(ownerCtx()).Objects()
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	mk := func(id, typ string, i int) {
		o := &storage.KnowledgeObject{
			ID: id, Type: typ, RawContent: "quote " + id, Source: page, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, InboxNote: "why " + id,
			CreatedAt: at.Add(time.Duration(i) * time.Second), UpdatedAt: at,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		require.NoError(t, objs.Create(ownerCtx(), o))
	}
	n := service.MaxPageHighlights + 1
	for i := range n {
		mk(fmt.Sprintf("hl-%04d", i), "note", i)
	}
	mk("secret-1", "contact", n)
	mk("secret-2", "contact", n+1)
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_pc_viewer", Grants: []sharing.Grant{{
		ID: "g-pc", Audience: "a", Policy: sharing.Policy{Name: "notes", Data: "type==note", Fields: map[string][]string{"note": {sharing.FieldAll}}},
	}}})
	require.NoError(t, err)
	return v
}

// servePageCapturesAs runs GET /captures?query as viewer.
func servePageCapturesAs(t *testing.T, v sharing.Viewer, svc *service.Service, query string) (int, pageCapturesBody, string) {
	t.Helper()
	req := httptest.NewRequestWithContext(sharing.WithViewer(context.Background(), v), http.MethodGet, "/api/v1/captures?"+query, nil)
	rr := httptest.NewRecorder()
	PageCaptures(svc).ServeHTTP(rr, req)
	var got pageCapturesBody
	if rr.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &got), rr.Body.String())
	}
	return rr.Code, got, rr.Body.String()
}

func pageIDs(t *testing.T, b pageCapturesBody) []string {
	t.Helper()
	ids := make([]string, 0, len(b.Data))
	for _, d := range b.Data {
		var id string
		require.NoError(t, json.Unmarshal(d["object_id"], &id))
		ids = append(ids, id)
	}
	return ids
}

// Past the cap the first page holds the oldest MaxPageHighlights and a
// next_cursor; sent back as cursor it fetches the rest, and the last
// page's next_cursor is null. Every page records no search history.
func TestPageCaptures_PagesByCursor(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const page = "https://example.com/long"
	pagedEnv(t, ts, page)
	src := "source=" + url.QueryEscape(page) + "&history=false"

	resp, body := getPageCaptures(t, ts, src)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var first pageCapturesBody
	require.NoError(t, json.Unmarshal(body, &first))
	require.Len(t, first.Data, service.MaxPageHighlights)
	assert.Equal(t, service.MaxPageHighlights, first.Total)
	require.NotNil(t, first.Cursor, "more remain: a cursor")
	assert.Equal(t, "hl-0000", pageIDs(t, first)[0])
	assert.NotContains(t, string(body), `"truncated"`)

	resp, body = getPageCaptures(t, ts, src+"&cursor="+url.QueryEscape(*first.Cursor))
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.Equal(t, "off", resp.Header.Get(HeaderSearchHistory))
	var second pageCapturesBody
	require.NoError(t, json.Unmarshal(body, &second))
	assert.Equal(t, []string{fmt.Sprintf("hl-%04d", service.MaxPageHighlights), "secret-1", "secret-2"}, pageIDs(t, second))
	assert.JSONEq(t, `"why secret-2"`, string(second.Data[2]["note"]), "the owner's fields on every page")
	assert.Nil(t, second.Cursor, string(body))
	assert.Contains(t, string(body), `"next_cursor":null`, "the last page: next_cursor null")
}

// An edited cursor, or one handed out for another page, is 400
// INVALID_PARAM naming cursor.
func TestPageCaptures_TamperedCursorIsBadRequest(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const page = "https://example.com/long"
	pagedEnv(t, ts, page)
	_, first, raw := servePageCapturesAs(t, sharing.Unrestricted, ts.svc, "source="+url.QueryEscape(page))
	require.NotNil(t, first.Cursor, raw)
	c := *first.Cursor
	dec, err := base64.RawURLEncoding.DecodeString(c)
	require.NoError(t, err)
	edited := base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(dec), "hl-0499", "hl-0498", 1)))
	require.NotEqual(t, c, edited, "fixture: the cursor names the last row")
	for _, q := range []string{
		"source=" + url.QueryEscape(page) + "&cursor=" + url.QueryEscape(edited),
		"source=" + url.QueryEscape("https://example.com/other") + "&cursor=" + url.QueryEscape(c),
	} {
		code, _, body := servePageCapturesAs(t, sharing.Unrestricted, ts.svc, q)
		require.Equal(t, http.StatusBadRequest, code, body)
		var env ErrorEnvelope
		require.NoError(t, json.Unmarshal([]byte(body), &env), body)
		assert.Equal(t, CodeInvalidParam, env.Error.Code)
		assert.Equal(t, "cursor", env.Error.Details["param"])
	}
}

// The cursor is a position, not a grant: a restricted caller paging, or
// replaying the owner's cursor, gets only the highlights it sees and
// never the owner's fields.
func TestPageCaptures_RestrictedCannotPageIntoOthers(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const page = "https://example.com/long"
	viewer := pagedEnv(t, ts, page)
	src := "source=" + url.QueryEscape(page)

	_, owner, raw := servePageCapturesAs(t, sharing.Unrestricted, ts.svc, src)
	require.NotNil(t, owner.Cursor, raw)

	code, mine, raw := servePageCapturesAs(t, viewer, ts.svc, src)
	require.Equal(t, http.StatusOK, code, raw)
	require.NotNil(t, mine.Cursor, raw)
	for _, cursor := range []string{*mine.Cursor, *owner.Cursor} {
		code, got, raw := servePageCapturesAs(t, viewer, ts.svc, src+"&cursor="+url.QueryEscape(cursor))
		require.Equal(t, http.StatusOK, code, raw)
		assert.Equal(t, []string{fmt.Sprintf("hl-%04d", service.MaxPageHighlights)}, pageIDs(t, got))
		assert.Nil(t, got.Cursor, raw)
		assert.NotContains(t, raw, "secret")
		assert.NotContains(t, raw, `"note"`)
		assert.NotContains(t, raw, `"stance"`)
	}
}

// forgePageCursor builds a well-formed cursor the way any client could:
// the checksum is no secret, so a valid one proves nothing about who
// was handed the cursor.
func forgePageCursor(source string, at time.Time, id string) string {
	pos := at.UTC().Format(time.RFC3339Nano) + "|" + id
	sum := sha256.Sum256([]byte("page-captures\x00" + source + "\x00" + pos))
	return base64.RawURLEncoding.EncodeToString(append(sum[:8], pos...))
}

// A forged cursor with a valid checksum, positioned at a row of the
// owner's the restricted caller cannot see, is accepted as a position
// and nothing more: the page holds only the caller's own rows, under its
// own view, never the hidden ones around that position.
func TestPageCaptures_ForgedCursorReturnsOnlyCallersRows(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	const page = "https://example.com/forged"
	objs := ts.svc.Store(ownerCtx()).Objects()
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	mk := func(id, typ string, i int) time.Time {
		t.Helper()
		created := at.Add(time.Duration(i) * time.Second)
		o := &storage.KnowledgeObject{
			ID: id, Type: typ, RawContent: "quote " + id, Source: page, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, InboxNote: "why " + id, CreatedAt: created, UpdatedAt: created,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		require.NoError(t, objs.Create(ownerCtx(), o))
		return created
	}
	mk("note-1", "note", 0)
	hiddenAt := mk("secret-1", "contact", 1)
	mk("note-2", "note", 2)
	mk("secret-2", "contact", 3)
	viewer, err := sharing.Compile(sharing.Input{PrincipalID: "prn_pc_viewer", Grants: []sharing.Grant{{
		ID: "g-pc", Audience: "a", Policy: sharing.Policy{Name: "notes", Data: "type==note", Fields: map[string][]string{"note": {sharing.FieldAll}}},
	}}})
	require.NoError(t, err)

	for name, tc := range map[string]struct {
		cursor string
		want   []string
	}{
		"at a hidden row":    {forgePageCursor(page, hiddenAt, "secret-1"), []string{"note-2"}},
		"before every row":   {forgePageCursor(page, at.Add(-time.Hour), "a"), []string{"note-1", "note-2"}},
		"past the last seen": {forgePageCursor(page, at.Add(2*time.Second), "note-2"), []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			code, got, raw := servePageCapturesAs(t, viewer, ts.svc, "source="+url.QueryEscape(page)+"&cursor="+url.QueryEscape(tc.cursor))
			require.Equal(t, http.StatusOK, code, raw)
			assert.Equal(t, tc.want, pageIDs(t, got))
			assert.Equal(t, len(tc.want), got.Total)
			assert.Nil(t, got.Cursor, raw)
			assert.NotContains(t, raw, "secret")
			assert.NotContains(t, raw, `"note"`)
			assert.NotContains(t, raw, `"stance"`)
		})
	}
}
