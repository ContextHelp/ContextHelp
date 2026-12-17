package http

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

// Each refused element answers its code and a message naming the index
// and the limit, never the value.
func TestCaptureElement_RefusalCodes(t *testing.T) {
	const marker = "MARKER-7f3a"
	for name, tc := range map[string]struct {
		elements []map[string]any
		code     string
		msg      string
	}{
		"no selector":    {[]map[string]any{{"selector": "#a", "content": "x"}, {"content": marker}}, "MISSING_SELECTOR", "elements[1].selector is required"},
		"blank content":  {[]map[string]any{{"selector": marker, "content": "  "}}, "MISSING_CONTENT", "elements[0].content is required"},
		"repeated":       {[]map[string]any{{"selector": marker, "content": "x"}, {"selector": marker, "content": "y"}}, "INVALID_REQUEST", "elements[1].selector repeats elements[0]"},
		"control char":   {[]map[string]any{{"selector": marker + "\u202e", "content": "x"}}, "INVALID_REQUEST", "elements[0].selector has a control character"},
		"invisible head": {[]map[string]any{{"selector": "#a", "content": "x", "heading": marker + "\u200b"}}, "INVALID_REQUEST", "elements[0].heading has an invisible character"},
	} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			code, resp := postCapture(t, ts, "/api/v1/capture/element", map[string]any{"url": elementsPage, "elements": tc.elements})
			assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
			assert.Contains(t, resp["raw"], `"code":"`+tc.code+`"`)
			assert.Contains(t, resp["raw"], tc.msg)
			assert.NotContains(t, resp["raw"], marker)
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
		assert.Equal(t, 0, countJobs(t, ts))
	})
}
