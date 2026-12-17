package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const elementsPage = "https://example.com/report"

// threeElements is an element capture body of three parts, the second
// with a heading, keyed when key is set.
func threeElements(key string) map[string]any {
	b := map[string]any{"url": elementsPage, "title": "Report", "pipeline": "text.short", "elements": []map[string]any{
		{"selector": "#summary", "content": "Revenue up."},
		{"selector": "table.results", "content": "| a | b |", "heading": "Results"},
		{"selector": "#notes", "content": "See appendix."},
	}}
	if key != "" {
		b["source_key"] = key
	}
	return b
}

var threeRefs = storage.ElementRefs{{Selector: "#summary"}, {Selector: "table.results", Heading: "Results"}, {Selector: "#notes"}}

// postElements posts body as the owner to a service over newDriver, runs
// its job to completion and returns the bundle and the job.
func postElements(t *testing.T, newDriver func(*testing.T) storage.StorageDriver, body map[string]any) (*testServerBundle, *storage.Job) {
	t.Helper()
	svc := newCaptureService(t, newDriver)
	ts := &testServerBundle{svc: svc}
	job := acceptedJob(t, svc, serveCaptureAs(t, sharing.Unrestricted, CaptureElement(svc), "/api/v1/capture/element", body))
	assert.Equal(t, threeRefs, job.UserElements, "the job carries the parts in order")
	done := runWorkerUntilDone(t, ts, job.ID)
	require.Equal(t, storage.JobCompleted, done.Status, "job error: %s", done.Error)
	return ts, done
}

// One capture of three elements is one object: its content the three
// texts joined by a blank line, its metadata elements the parts in order,
// part of the page object of its URL; the job's parts read back.
func captureElementsStored(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts, done := postElements(t, newDriver, threeElements(""))
	assert.Equal(t, threeRefs, done.UserElements)
	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), done.ResultID)
	require.NoError(t, err)
	require.NotNil(t, obj)
	assert.Equal(t, "Revenue up.\n\n| a | b |\n\nSee appendix.", obj.RawContent)
	refs, ok := storage.ElementsOf(obj.Metadata)
	require.True(t, ok, "metadata %v", obj.Metadata)
	assert.Equal(t, threeRefs, refs)
	stub := objectBySourceKey(t, ts, elementsPage)
	require.NotNil(t, stub, "no page object for the URL")
	assert.Equal(t, stub.ID, done.UserPartOf)
	parents, _ := partOf(t, ts, obj.ID)
	assert.Equal(t, []string{stub.ID}, parents)
}

// An erasure tombstone on the capture's source key clears the job's
// parts with its other user content.
func captureElementsTombstone(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	const key = elementsPage + "#el:0123456789abcdef"
	ts, done := postElements(t, newDriver, threeElements(key))
	st := ts.svc.Store(ownerCtx())
	require.NoError(t, st.Tombstones().Put(ownerCtx(), &storage.ErasureTombstone{SourceKey: key, Source: elementsPage}))
	job, err := st.Jobs().Get(ownerCtx(), done.ID)
	require.NoError(t, err)
	assert.Empty(t, job.UserElements)
	assert.Empty(t, job.Payload)
}

// Deleting the object clears its job's parts and payload.
func captureElementsDelete(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ts, done := postElements(t, newDriver, threeElements(""))
	st := ts.svc.Store(ownerCtx())
	require.NoError(t, st.Objects().Delete(ownerCtx(), done.ResultID))
	job, err := st.Jobs().Get(ownerCtx(), done.ID)
	require.NoError(t, err)
	assert.Empty(t, job.UserElements)
	assert.Empty(t, job.Payload)
}

func TestCaptureElement_Elements(t *testing.T) { captureElementsStored(t, storageutil.NewTestDriver) }
func TestCaptureElement_Tombstone(t *testing.T) {
	captureElementsTombstone(t, storageutil.NewTestDriver)
}
func TestCaptureElement_Delete(t *testing.T) { captureElementsDelete(t, storageutil.NewTestDriver) }

// The single-element body is gone: a top-level selector and content is a
// body without elements, 400 MISSING_ELEMENTS, nothing enqueued.
func TestCaptureElement_OldBodyRefused(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	code, resp := postCapture(t, ts, "/api/v1/capture/element", map[string]any{
		"url": elementsPage, "selector": "#main", "content": "element text", "pipeline": "text.short",
	})
	assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
	assert.Contains(t, resp["raw"], `"code":"MISSING_ELEMENTS"`)
	assert.Equal(t, 0, countJobs(t, ts))
}

// errorDetails decodes the details of the error envelope raw.
func errorDetails(t *testing.T, raw any) map[string]any {
	t.Helper()
	s, ok := raw.(string)
	require.True(t, ok, "raw body %v", raw)
	var env struct {
		Error struct {
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal([]byte(s), &env), "%s", s)
	return env.Error.Details
}

// Each refused element answers its code, a message naming the index and
// the limit, never the value, and details naming the element's index and
// field, so a client never parses the message. A refusal of the list as
// a whole names the field elements and no index.
func TestCaptureElement_RefusalCodes(t *testing.T) {
	const marker = "MARKER-7f3a"
	at := func(i int, field string) map[string]any { return map[string]any{"index": float64(i), "field": field} }
	for name, tc := range map[string]struct {
		elements []map[string]any
		code     string
		msg      string
		details  map[string]any
	}{
		"no elements":    {[]map[string]any{}, "MISSING_ELEMENTS", "elements is required", map[string]any{"field": "elements"}},
		"no selector":    {[]map[string]any{{"selector": "#a", "content": "x"}, {"content": marker}}, "MISSING_SELECTOR", "elements[1].selector is required", at(1, "selector")},
		"blank content":  {[]map[string]any{{"selector": marker, "content": "  "}}, "MISSING_CONTENT", "elements[0].content is required", at(0, "content")},
		"repeated":       {[]map[string]any{{"selector": marker, "content": "x"}, {"selector": marker, "content": "y"}}, "INVALID_REQUEST", "elements[1].selector repeats elements[0]", at(1, "selector")},
		"control char":   {[]map[string]any{{"selector": marker + "\u202e", "content": "x"}}, "INVALID_REQUEST", "elements[0].selector has a control character", at(0, "selector")},
		"invisible head": {[]map[string]any{{"selector": "#a", "content": "x", "heading": marker + "\u200b"}}, "INVALID_REQUEST", "elements[0].heading has an invisible character", at(0, "heading")},
		"content limit": {[]map[string]any{{"selector": "#a", "content": "x"}, {"selector": "#b", "content": strings.Repeat("a", service.MaxCaptureElementBytes+1)}},
			"INVALID_REQUEST", "elements[1].content is 524289 bytes, the limit is 524288", at(1, "content")},
		"heading auth_state": {[]map[string]any{{"selector": "#a", "content": "x", "heading": "H"}}, "INVALID_REQUEST", "elements[0].heading is refused on a capture with auth_state", at(0, "heading")},
	} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			body := map[string]any{"url": elementsPage, "elements": tc.elements}
			if name == "heading auth_state" {
				body["auth_state"] = "logged_in"
			}
			code, resp := postCapture(t, ts, "/api/v1/capture/element", body)
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
			assert.Contains(t, resp["raw"], `"code":"`+tc.code+`"`)
			assert.Contains(t, resp["raw"], tc.msg)
			assert.NotContains(t, resp["raw"], marker)
			assert.Equal(t, tc.details, errorDetails(t, resp["raw"]))
			assert.Equal(t, 0, countJobs(t, ts))
		})
	}
}

// A capture holds at most 50 elements: 50 is accepted, 51 is 400
// INVALID_REQUEST naming the count and the limit, nothing enqueued.
func TestCaptureElement_CountLimit(t *testing.T) {
	many := func(n int) []map[string]any {
		out := make([]map[string]any, n)
		for i := range out {
			out[i] = map[string]any{"selector": fmt.Sprintf("#e%d", i), "content": "x"}
		}
		return out
	}
	t.Run("50 accepted", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		code, resp := postCapture(t, ts, "/api/v1/capture/element", map[string]any{"url": elementsPage, "pipeline": "text.short", "elements": many(50)})
		assert.Equal(t, http.StatusAccepted, code, "%v", resp)
		assert.Equal(t, 1, countJobs(t, ts))
	})
	t.Run("51 refused", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		code, resp := postCapture(t, ts, "/api/v1/capture/element", map[string]any{"url": elementsPage, "pipeline": "text.short", "elements": many(51)})
		assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
		assert.Contains(t, resp["raw"], `"code":"INVALID_REQUEST"`)
		assert.Contains(t, resp["raw"], "elements: 51 items, the limit is 50")
		assert.Equal(t, map[string]any{"field": "elements"}, errorDetails(t, resp["raw"]))
		assert.Equal(t, 0, countJobs(t, ts))
	})
}

// The element body is decoded strictly, as ctxt decodes an elements
// file: a key that is not exactly one the body takes (another case
// included), in the body or in an element, is 400 INVALID_REQUEST naming
// it in details.field (details.index for an element); a null element or
// a value of the wrong type is refused the same way. A body without elements is MISSING_ELEMENTS
// whatever else it holds. Nothing is enqueued.
func TestCaptureElement_StrictBody(t *testing.T) {
	elem := map[string]any{"selector": "#a", "content": "x"}
	for name, tc := range map[string]struct {
		body    map[string]any
		code    string
		msg     string
		details map[string]any
	}{
		"unknown body key": {map[string]any{"url": elementsPage, "elements": []any{elem}, "selecter": "#a"},
			"INVALID_REQUEST", `the body has an unknown field "selecter"`, map[string]any{"field": "selecter"}},
		"body key in another case": {map[string]any{"URL": elementsPage, "elements": []any{elem}},
			"INVALID_REQUEST", `the body has an unknown field "URL"`, map[string]any{"field": "URL"}},
		"unknown element key": {map[string]any{"url": elementsPage, "elements": []any{elem, map[string]any{"selector": "#b", "content": "y", "text": "z"}}},
			"INVALID_REQUEST", `elements[1] has an unknown field "text"`, map[string]any{"field": "text", "index": float64(1)}},
		"element key in another case": {map[string]any{"url": elementsPage, "elements": []any{map[string]any{"selector": "#a", "Content": "x"}}},
			"INVALID_REQUEST", `elements[0] has an unknown field "Content"`, map[string]any{"field": "Content", "index": float64(0)}},
		"null element": {map[string]any{"url": elementsPage, "elements": []any{elem, nil}},
			"INVALID_REQUEST", "elements[1] is null", map[string]any{"field": "elements", "index": float64(1)}},
		"wrong-typed element value": {map[string]any{"url": elementsPage, "elements": []any{elem, map[string]any{"selector": 5, "content": "y"}}},
			"INVALID_REQUEST", `elements[1] field "selector" must be a string, not a number`, map[string]any{"field": "selector", "index": float64(1)}},
		"wrong-typed body value": {map[string]any{"url": 5, "elements": []any{elem}},
			"INVALID_REQUEST", `the body field "url" must be a string, not a number`, map[string]any{"field": "url"}},
		"old body": {map[string]any{"url": elementsPage, "selector": "#a", "content": "x"},
			"MISSING_ELEMENTS", "elements is required", map[string]any{"field": "elements"}},
	} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			code, resp := postCapture(t, ts, "/api/v1/capture/element", tc.body)
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
			var env ErrorEnvelope
			require.NoError(t, json.Unmarshal([]byte(resp["raw"]), &env), "%v", resp)
			assert.Equal(t, tc.code, env.Error.Code)
			assert.Equal(t, tc.msg, env.Error.Message)
			assert.Equal(t, tc.details, errorDetails(t, resp["raw"]))
			assert.Equal(t, 0, countJobs(t, ts))
		})
	}
	t.Run("not JSON", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		code, resp := postCapture(t, ts, "/api/v1/capture/element", map[string]any{"url": elementsPage, "elements": "x"})
		assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
		assert.Contains(t, resp["raw"], `"code":"BAD_REQUEST"`)
	})
}
