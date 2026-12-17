package http

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// countStep counts its runs; with body set it stands in for a fetch and
// makes it the draft's content.
type countStep struct {
	runs *atomic.Int32
	body string
}

// Name is a network step's when it stands in for a fetch, so the
// pipeline is one that fetches its content.
func (s countStep) Name() string {
	if s.body != "" {
		return "url_fetcher"
	}
	return "count"
}
func (s countStep) Contract() pipeline.StepContract { return pipeline.StepContract{} }
func (s countStep) Run(_ context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	s.runs.Add(1)
	if s.body != "" {
		d.RawContent, d.TextContent = s.body, s.body
	}
	return d, nil
}

// fetchedBody is what the url.count pipeline "fetches".
const fetchedBody = "the page as the server fetched it"

// countingBundle is a test server whose count pipeline (content as given)
// and url.count pipeline (a stand-in fetch) count pipeline runs. With
// drop, duplicates.policy is drop with the exact check on.
func countingBundle(t *testing.T, drop bool) (*testServerBundle, *atomic.Int32) {
	t.Helper()
	ts := newTestServerBundle(t)
	t.Cleanup(ts.Close)
	runs := &atomic.Int32{}
	ts.svc.Pipes.Upsert("count", &pipeline.Pipeline{PipelineName: "count", Steps: []pipeline.PipelineStep{countStep{runs: runs}}})
	ts.svc.Pipes.Upsert("url.count", &pipeline.Pipeline{PipelineName: "url.count",
		Steps: []pipeline.PipelineStep{countStep{runs: runs, body: fetchedBody}}})
	if drop {
		ts.svc.Cfg.Duplicates = config.DuplicatesConfig{Policy: "drop", CheckExact: true}
	}
	return ts, runs
}

func jobTotal(t *testing.T, ts *testServerBundle) int {
	t.Helper()
	jobs, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	return len(jobs)
}

// A repeat capture of the same content, with the same sitting, attach
// target and page, costs no pipeline run under duplicates.policy drop:
// the answer is the stored object, nothing is enqueued, the links stay
// as they were.
func TestCapture_RepeatCostsNoPipelineRun(t *testing.T) {
	cases := []struct {
		name string
		path string
		body map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/page", "title": "Page", "content": "the whole page about voles"}},
		{"selection", "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/sel", "selection": "a passage about voles"}},
		{"element", "/api/v1/capture/element", map[string]any{
			"url": "https://example.com/el", "elements": []map[string]any{{"selector": "#t", "content": "| vole | 3 |"}}}},
		{"selection attached", "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/att", "selection": "an attached passage about voles", "attach_to": "page-target"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts, runs := countingBundle(t, true)
			seedPage(t, ts, "page-target", "https://example.com/earlier")
			c.body["pipeline"] = "count"
			c.body["sitting_id"] = "sit-1"
			first := captureDone(t, ts, c.path, c.body)
			require.EqualValues(t, 1, runs.Load())
			parents, _ := partOf(t, ts, first.ResultID)

			ts.pastDedupWindow()
			code, resp := postCapture(t, ts, c.path, c.body)
			require.Equal(t, http.StatusAccepted, code, "%v", resp)
			assert.Equal(t, first.ResultID, resp["job_id"], "the repeat is answered with the stored object")
			assert.EqualValues(t, 1, runs.Load(), "the repeat ran the pipeline")
			assert.Equal(t, 1, jobTotal(t, ts), "the repeat enqueued a job")
			again, _ := partOf(t, ts, first.ResultID)
			assert.Equal(t, parents, again)
		})
	}
}

// A replayed batch (each capture its own idempotency key, one sitting)
// is answered with the jobs the first post enqueued: no pipeline run, no
// job.
func TestCapture_ReplayedBatchCostsNoPipelineRun(t *testing.T) {
	ts, runs := countingBundle(t, true)
	batch := []map[string]any{
		{"url": "https://example.com/b", "selection": "first passage about shrews", "idempotency_key": "k-1"},
		{"url": "https://example.com/b", "selection": "second passage about shrews", "idempotency_key": "k-2"},
		{"url": "https://example.com/b", "selection": "third passage about shrews", "idempotency_key": "k-3"},
	}
	var ids []string
	for _, body := range batch {
		body["pipeline"], body["sitting_id"] = "count", "sit-b"
		ids = append(ids, captureDone(t, ts, "/api/v1/capture/selection", body).ID)
	}
	require.EqualValues(t, 3, runs.Load())
	for i, body := range batch {
		code, resp := postCapture(t, ts, "/api/v1/capture/selection", body)
		require.Equal(t, http.StatusAccepted, code, "%v", resp)
		assert.Equal(t, ids[i], resp["job_id"])
	}
	assert.EqualValues(t, 3, runs.Load(), "the replay ran the pipeline")
	assert.Equal(t, 3, jobTotal(t, ts))
}

// A repeat with a new sitting and a new attach target still costs no
// run: the link and the sitting are applied to the stored object.
func TestCapture_RepeatAppliesNewLinkAndSitting(t *testing.T) {
	ts, runs := countingBundle(t, true)
	seedPage(t, ts, "page-target", "https://example.com/earlier")
	const u = "https://example.com/again"
	body := map[string]any{"url": u, "selection": "a passage about moles", "pipeline": "count", "sitting_id": "sit-1"}
	first := captureDone(t, ts, "/api/v1/capture/selection", body)
	stub := objectBySourceKey(t, ts, u)
	require.NotNil(t, stub)

	body["sitting_id"], body["attach_to"] = "sit-2", "page-target"
	code, resp := postCapture(t, ts, "/api/v1/capture/selection", body)
	require.Equal(t, http.StatusAccepted, code, "%v", resp)
	assert.Equal(t, first.ResultID, resp["job_id"])
	assert.EqualValues(t, 1, runs.Load())
	parents, inverse := partOf(t, ts, first.ResultID)
	assert.ElementsMatch(t, []string{stub.ID, "page-target"}, parents)
	assert.ElementsMatch(t, []string{stub.ID, "page-target"}, inverse)
	obj, err := ts.svc.GetObject(ownerCtx(), first.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "sit-2", obj.Metadata[storage.MetadataSittingID])

	// attach_to the caller cannot see is still a 404 on a repeat.
	body["attach_to"] = "no-such-object"
	code, resp = postCapture(t, ts, "/api/v1/capture/selection", body)
	assert.Equal(t, http.StatusNotFound, code, "%v", resp)
}

// Without the drop policy a repeat runs the pipeline (as any duplicate
// does) and the worker still applies its sitting to the stored object.
func TestCapture_RepeatUnderWarnAppliesSitting(t *testing.T) {
	ts, _ := countingBundle(t, false)
	body := map[string]any{"url": "https://example.com/w", "selection": "a passage about hares", "pipeline": "count", "sitting_id": "sit-1"}
	first := captureDone(t, ts, "/api/v1/capture/selection", body)
	body["sitting_id"] = "sit-2"
	ts.pastDedupWindow()
	again := captureDone(t, ts, "/api/v1/capture/selection", body)
	require.Equal(t, first.ResultID, again.ResultID)
	obj, err := ts.svc.GetObject(ownerCtx(), first.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "sit-2", obj.Metadata[storage.MetadataSittingID])
}

// attach_to and sitting_id are identifiers: over 512 bytes is a 400
// INVALID_REQUEST on every capture endpoint, nothing enqueued.
func TestCapture_LinkFieldsOverLimit(t *testing.T) {
	long := strings.Repeat("x", 513)
	for _, path := range []string{"/api/v1/capture/page", "/api/v1/capture/selection", "/api/v1/capture/element"} {
		for _, field := range []string{"attach_to", "sitting_id"} {
			t.Run(path+" "+field, func(t *testing.T) {
				ts := newTestServerBundle(t)
				defer ts.Close()
				code, resp := postCapture(t, ts, path, map[string]any{
					"url": "https://example.com/x", "selection": "s", "content": "c", "elements": []map[string]any{{"selector": "#c", "content": "c"}},
					"pipeline": "text.short", field: long,
				})
				assert.Equal(t, http.StatusBadRequest, code, "%v", resp)
				assert.Contains(t, resp["raw"]+resp["error"], "INVALID_REQUEST")
				assert.Equal(t, 0, jobTotal(t, ts))
			})
		}
	}
}

// A selection or element from a URL longer than the source key limit is
// stored without a stub page object and without a page link.
func TestCapture_LongURLNoStubNoLink(t *testing.T) {
	for _, n := range []int{600, 4000} {
		for _, c := range []struct {
			path string
			body map[string]any
		}{
			{"/api/v1/capture/selection", map[string]any{"selection": "a passage from a long url"}},
			{"/api/v1/capture/element", map[string]any{"elements": []map[string]any{{"selector": "#t", "content": "a cell from a long url"}}}},
		} {
			t.Run(fmt.Sprintf("%s %d", c.path, n), func(t *testing.T) {
				ts, _ := countingBundle(t, false)
				u := "https://example.com/?q=" + strings.Repeat("a", n)
				c.body["url"], c.body["pipeline"] = u, "count"
				job := captureDone(t, ts, c.path, c.body)
				parents, _ := partOf(t, ts, job.ResultID)
				assert.Empty(t, parents)
				objs, _, err := ts.svc.ListObjects(ownerCtx(), storage.ObjectFilter{Limit: 10, Status: storage.ObjectStatusAll})
				require.NoError(t, err)
				assert.Len(t, objs, 1, "a stub page object was created")
			})
		}
	}
}

// A page capture without source_key is not keyed on its URL: it is a
// capture of its own, and a stub under the URL stays a stub.
func TestCapture_PageWithoutSourceKeyLeavesStub(t *testing.T) {
	ts, _ := countingBundle(t, false)
	const u = "https://example.com/unkeyed"
	captureDone(t, ts, "/api/v1/capture/selection", map[string]any{"url": u, "selection": "a passage about stoats", "pipeline": "count"})
	stub := objectBySourceKey(t, ts, u)
	require.NotNil(t, stub)
	page := captureDone(t, ts, "/api/v1/capture/page", map[string]any{"url": u, "content": "the stoat page", "pipeline": "count"})
	assert.NotEqual(t, stub.ID, page.ResultID)
	still := objectBySourceKey(t, ts, u)
	require.NotNil(t, still)
	assert.Equal(t, true, still.Metadata[storage.MetadataPageStub])
}

// A server-fetched page capture (no content) keyed on a stubbed URL
// fills the stub with what the pipeline fetched and clears page_stub,
// also when another object holds the fetched content's hash (the stub
// then stores none).
func TestCapture_FetchedPageCaptureFillsStub(t *testing.T) {
	for _, taken := range []bool{false, true} {
		t.Run(fmt.Sprintf("hash taken %v", taken), func(t *testing.T) { fetchedFillsStub(t, taken) })
	}
}

func fetchedFillsStub(t *testing.T, hashTaken bool) {
	ts, runs := countingBundle(t, false)
	const u = "https://example.com/fetched"
	if hashTaken {
		now := time.Now().UTC()
		require.NoError(t, ts.svc.Store(ownerCtx()).Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: "same-body", Type: "text", RawContent: fetchedBody, TextContent: fetchedBody, Source: "elsewhere",
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
			ContentHash: storageutil.ContentHash(fetchedBody, u),
		}))
	}
	sel := captureDone(t, ts, "/api/v1/capture/selection", map[string]any{"url": u, "selection": "a passage about weasels", "pipeline": "count"})
	stub := objectBySourceKey(t, ts, u)
	require.NotNil(t, stub)

	page := captureDone(t, ts, "/api/v1/capture/page", map[string]any{"url": u, "source_key": u, "pipeline": "url.count", "sitting_id": "sit-f"})
	assert.EqualValues(t, 2, runs.Load())
	assert.Equal(t, stub.ID, page.ResultID)
	filled, err := ts.svc.GetObject(ownerCtx(), stub.ID)
	require.NoError(t, err)
	assert.Equal(t, fetchedBody, filled.RawContent)
	assert.Nil(t, filled.Metadata[storage.MetadataPageStub], "still marked a stub")
	assert.Equal(t, "sit-f", filled.Metadata[storage.MetadataSittingID])
	if hashTaken {
		assert.Empty(t, filled.ContentHash)
	} else {
		assert.Equal(t, storageutil.ContentHash(fetchedBody, u), filled.ContentHash)
	}
	parents, _ := partOf(t, ts, sel.ResultID)
	assert.Equal(t, []string{stub.ID}, parents)
}

// settleRepeat runs the job a repeat capture answered with, if it was
// one rather than the stored object, so the run count covers it.
func settleRepeat(t *testing.T, ts *testServerBundle, resp map[string]string, stored string) {
	t.Helper()
	if id := resp["job_id"]; id != "" && id != stored {
		runWorkerUntilDone(t, ts, id)
	}
}

// Under the default duplicates policy, a capture that sends content and
// a source_key an object the caller sees already holds, with the same
// content hash, is answered with that object: no job, no pipeline run.
func TestCapture_KeyedRepeatCostsNoRunUnderDefaultPolicy(t *testing.T) {
	cases := []struct {
		name string
		path string
		body map[string]any
	}{
		{"page", "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/kp", "source_key": "https://example.com/kp", "title": "Page", "content": "the whole page about otters"}},
		{"selection", "/api/v1/capture/selection", map[string]any{
			"url": "https://example.com/ks", "source_key": "sel:ks-1", "selection": "a passage about otters"}},
		{"element", "/api/v1/capture/element", map[string]any{
			"url": "https://example.com/ke", "source_key": "el:ke-1", "elements": []map[string]any{{"selector": "#t", "content": "| otter | 2 |"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ts, runs := countingBundle(t, false)
			c.body["pipeline"], c.body["sitting_id"] = "count", "sit-1"
			first := captureDone(t, ts, c.path, c.body)
			require.EqualValues(t, 1, runs.Load())
			parents, _ := partOf(t, ts, first.ResultID)

			ts.pastDedupWindow()
			code, resp := postCapture(t, ts, c.path, c.body)
			require.Equal(t, http.StatusAccepted, code, "%v", resp)
			settleRepeat(t, ts, resp, first.ResultID)
			assert.Equal(t, first.ResultID, resp["job_id"], "the repeat is answered with the stored object")
			assert.EqualValues(t, 1, runs.Load(), "the repeat ran the pipeline")
			assert.Equal(t, 1, jobTotal(t, ts), "the repeat enqueued a job")
			again, _ := partOf(t, ts, first.ResultID)
			assert.Equal(t, parents, again)
		})
	}
}

// A replayed batch under the default policy is answered with the jobs
// the first post enqueued, keyed or not: no pipeline run, no job.
func TestCapture_ReplayedBatchCostsNoRunUnderDefaultPolicy(t *testing.T) {
	ts, runs := countingBundle(t, false)
	batch := []map[string]any{
		{"url": "https://example.com/rb", "selection": "first passage about badgers", "idempotency_key": "k-1"},
		{"url": "https://example.com/rb", "selection": "second passage about badgers", "idempotency_key": "k-2", "source_key": "sel:rb-2"},
		{"url": "https://example.com/rb", "selection": "third passage about badgers", "idempotency_key": "k-3"},
	}
	var ids []string
	for _, body := range batch {
		body["pipeline"], body["sitting_id"] = "count", "sit-b"
		ids = append(ids, captureDone(t, ts, "/api/v1/capture/selection", body).ID)
	}
	require.EqualValues(t, 3, runs.Load())
	for i, body := range batch {
		code, resp := postCapture(t, ts, "/api/v1/capture/selection", body)
		require.Equal(t, http.StatusAccepted, code, "%v", resp)
		assert.Equal(t, ids[i], resp["job_id"])
	}
	assert.EqualValues(t, 3, runs.Load(), "the replay ran the pipeline")
	assert.Equal(t, 3, jobTotal(t, ts))
}

// A keyed repeat applies what it newly carries (attach target, sitting,
// note, hints) to the stored object, still with no run; an attach_to the
// caller cannot see is still a 404.
func TestCapture_KeyedRepeatAppliesSubmission(t *testing.T) {
	ts, runs := countingBundle(t, false)
	seedPage(t, ts, "page-target", "https://example.com/earlier")
	body := map[string]any{"url": "https://example.com/ka", "source_key": "sel:ka", "selection": "a passage about minks",
		"pipeline": "count", "sitting_id": "sit-1"}
	first := captureDone(t, ts, "/api/v1/capture/selection", body)
	stub := objectBySourceKey(t, ts, "https://example.com/ka")
	require.NotNil(t, stub)

	body["sitting_id"], body["attach_to"], body["note"], body["hints"] = "sit-2", "page-target", "seen again", []string{"mustelid"}
	code, resp := postCapture(t, ts, "/api/v1/capture/selection", body)
	require.Equal(t, http.StatusAccepted, code, "%v", resp)
	settleRepeat(t, ts, resp, first.ResultID)
	assert.Equal(t, first.ResultID, resp["job_id"])
	assert.EqualValues(t, 1, runs.Load())
	assert.Equal(t, 1, jobTotal(t, ts))
	parents, inverse := partOf(t, ts, first.ResultID)
	assert.ElementsMatch(t, []string{stub.ID, "page-target"}, parents)
	assert.ElementsMatch(t, []string{stub.ID, "page-target"}, inverse)
	obj, err := ts.svc.GetObject(ownerCtx(), first.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "sit-2", obj.Metadata[storage.MetadataSittingID])
	assert.Equal(t, "seen again", obj.InboxNote)
	var labels []string
	for _, tag := range obj.Tags {
		labels = append(labels, tag.Label)
	}
	assert.Contains(t, labels, "mustelid")

	body["attach_to"] = "no-such-object"
	code, resp = postCapture(t, ts, "/api/v1/capture/selection", body)
	assert.Equal(t, http.StatusNotFound, code, "%v", resp)
	assert.Equal(t, 1, jobTotal(t, ts))
}

// New content under the same key is an update: it runs the pipeline.
// A server-fetched page capture (no content) runs it every time: the
// server cannot know the page is unchanged without fetching it.
func TestCapture_KeyedChangeOrFetchRuns(t *testing.T) {
	t.Run("changed content", func(t *testing.T) {
		ts, runs := countingBundle(t, false)
		body := map[string]any{"url": "https://example.com/kc", "source_key": "https://example.com/kc", "content": "v1 about voles", "pipeline": "count"}
		first := captureDone(t, ts, "/api/v1/capture/page", body)
		body["content"] = "v2 about voles"
		again := captureDone(t, ts, "/api/v1/capture/page", body)
		assert.Equal(t, first.ResultID, again.ResultID)
		assert.EqualValues(t, 2, runs.Load())
	})
	t.Run("server fetched", func(t *testing.T) {
		ts, runs := countingBundle(t, false)
		body := map[string]any{"url": "https://example.com/kf", "source_key": "https://example.com/kf", "pipeline": "url.count"}
		first := captureDone(t, ts, "/api/v1/capture/page", body)
		ts.pastDedupWindow()
		again := captureDone(t, ts, "/api/v1/capture/page", body)
		assert.Equal(t, first.ResultID, again.ResultID)
		assert.EqualValues(t, 2, runs.Load())
	})
}

// A keyed repeat carrying a new stance sets it on the stored object and
// appends to its history, still with no run; the same stance again
// appends nothing.
func TestCapture_KeyedRepeatAppliesStance(t *testing.T) {
	ts, runs := countingBundle(t, false)
	body := map[string]any{"url": "https://example.com/kst", "source_key": "sel:kst", "selection": "a passage about stoats",
		"pipeline": "count", "stance": "agree"}
	first := captureDone(t, ts, "/api/v1/capture/selection", body)

	body["stance"] = "lean-disagree"
	code, resp := postCapture(t, ts, "/api/v1/capture/selection", body)
	require.Equal(t, http.StatusAccepted, code, "%v", resp)
	settleRepeat(t, ts, resp, first.ResultID)
	assert.EqualValues(t, 1, runs.Load())
	assert.Equal(t, 1, jobTotal(t, ts))
	obj, err := ts.svc.GetObject(ownerCtx(), first.ResultID)
	require.NoError(t, err)
	require.NotNil(t, obj.Stance)
	assert.Equal(t, storage.StanceLeanDisagree, *obj.Stance)
	require.Len(t, obj.StanceHistory, 1)
	assert.Equal(t, storage.StanceAgree, *obj.StanceHistory[0].Previous)

	code, resp = postCapture(t, ts, "/api/v1/capture/selection", body)
	require.Equal(t, http.StatusAccepted, code, "%v", resp)
	settleRepeat(t, ts, resp, first.ResultID)
	obj, err = ts.svc.GetObject(ownerCtx(), first.ResultID)
	require.NoError(t, err)
	assert.Len(t, obj.StanceHistory, 1, "the same stance appended history")
}
