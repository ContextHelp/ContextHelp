package http

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// ingestKeyed posts a pipeline submission and runs the worker until its
// job settles.
func ingestKeyed(t *testing.T, ts *testServerBundle, body map[string]any) *storage.Job {
	t.Helper()
	return runWorkerUntilDone(t, ts, postAnalyze(t, ts, body))
}

func ftsIDs(t *testing.T, ts *testServerBundle, q, status string) []string {
	t.Helper()
	objs, err := ts.svc.Store(ownerCtx()).Objects().FTSSearch(ownerCtx(), q, storage.ObjectFilter{Limit: 10, Status: status})
	require.NoError(t, err)
	var ids []string
	for _, o := range objs {
		ids = append(ids, o.ID)
	}
	return ids
}

func autoTagLabels(tags []storage.Tag) map[string]bool {
	out := map[string]bool{}
	for _, tag := range tags {
		if tag.Source != "user" {
			out[tag.Label] = true
		}
	}
	return out
}

func countAll(t *testing.T, ts *testServerBundle) int {
	t.Helper()
	_, total, err := ts.svc.Store(ownerCtx()).Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll})
	require.NoError(t, err)
	return total
}

const (
	bodyV1 = "aardvark burrows and aardvark termite diets in the savanna"
	bodyV2 = "pangolin scales and pangolin trafficking across the forest"
)

// A re-submission under a stored source key whose body differs replaces
// the body in place: same object, new raw and text content, the old text
// gone from the full-text index, the derived output re-derived from the
// new body, the caller's note and data applied.
func TestSourceKeyResubmitReplacesBody(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	j1 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:1", "source": "test", "hints": []string{"mine"}})
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)
	v1, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	require.True(t, autoTagLabels(v1.Tags)["aardvark"], "fixture: v1 derives an aardvark tag: %+v", v1.Tags)

	j2 := ingestKeyed(t, ts, map[string]any{"content": bodyV2, "source_key": "doc:1", "source": "test", "note": "v2 note"})
	require.Equal(t, storage.JobCompleted, j2.Status, "job error: %s", j2.Error)
	require.Equal(t, j1.ResultID, j2.ResultID, "the keyed re-submission answers the stored object")
	assert.Equal(t, 1, countAll(t, ts))

	v2, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, bodyV2, v2.RawContent)
	assert.Contains(t, v2.TextContent, "pangolin")
	assert.NotContains(t, v2.TextContent, "aardvark")
	assert.NotEqual(t, v1.ContentHash, v2.ContentHash)
	assert.NotEmpty(t, v2.ContentHash)
	assert.Equal(t, "v2 note", v2.InboxNote)
	assert.Equal(t, v1.CreatedAt.Unix(), v2.CreatedAt.Unix())
	assert.Equal(t, 2, v2.ReinforcementCount)

	auto := autoTagLabels(v2.Tags)
	assert.True(t, auto["pangolin"], "derived tags follow the new body: %+v", v2.Tags)
	assert.False(t, auto["aardvark"], "derived tags of the old body are gone: %+v", v2.Tags)
	assert.Contains(t, v2.Tags, storage.Tag{Label: "mine", Source: "user", Weight: 1}, "a user hint stays")

	assert.Equal(t, []string{j1.ResultID}, ftsIDs(t, ts, "pangolin", ""), "FTS finds the new body")
	assert.Empty(t, ftsIDs(t, ts, "aardvark", ""), "FTS no longer finds the old body")
}

// The same body again under the key is not re-analysed: the stored body
// and derived output stay, only the note changes.
func TestSourceKeyResubmitSameBodyIsNotReanalysed(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	j1 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:same", "source": "test"})
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)
	v1, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)

	// Past the dedup window: within it the owner's same body with a new
	// note is merged into the capture without a job.
	ts.pastDedupWindow()
	j2 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:same", "source": "test", "note": "only the note"})
	require.Equal(t, storage.JobCompleted, j2.Status, "job error: %s", j2.Error)
	require.Equal(t, j1.ResultID, j2.ResultID)

	v2, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "only the note", v2.InboxNote)
	assert.Equal(t, v1.RawContent, v2.RawContent)
	assert.Equal(t, v1.ContentHash, v2.ContentHash)
	assert.Equal(t, v1.Tags, v2.Tags)
	assert.Equal(t, v1.Graph, v2.Graph)
	assert.Equal(t, v1.Pipeline, v2.Pipeline, "a re-analysis would restamp the pipeline")
	assert.Equal(t, v1.DerivationSig, v2.DerivationSig)
}

// ReplaceBody itself: the stored body again is no replacement: nothing
// derived changes, and the re-submission only reinforces the object.
func TestReplaceBodySameContentOnlyReinforces(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	j1 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:noop", "source": "test"})
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)
	before, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)

	out, err := ts.svc.ReplaceBody(ownerCtx(), j1.ResultID, storageutil.BodyReplacement{Content: bodyV1, Pipeline: before.Pipeline})
	require.NoError(t, err)
	assert.Equal(t, storageutil.BodyKept, out)
	after, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, before.RawContent, after.RawContent)
	assert.Equal(t, before.TextContent, after.TextContent)
	assert.Equal(t, before.ContentHash, after.ContentHash)
	assert.Equal(t, before.Tags, after.Tags)
	assert.Equal(t, before.Summaries, after.Summaries)
	assert.Equal(t, before.Graph, after.Graph)
	assert.Equal(t, before.Pipeline, after.Pipeline)
	assert.Equal(t, before.DerivationSig, after.DerivationSig)
	assert.Equal(t, before.ReinforcementCount+1, after.ReinforcementCount)
}

// Another source key is another source: a new object.
func TestSourceKeyResubmitOtherKeyIsNewObject(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	j1 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:a", "source": "test"})
	j2 := ingestKeyed(t, ts, map[string]any{"content": bodyV2, "source_key": "doc:b", "source": "test"})
	require.Equal(t, storage.JobCompleted, j2.Status, "job error: %s", j2.Error)
	require.NotEqual(t, j1.ResultID, j2.ResultID)
	assert.Equal(t, 2, countAll(t, ts))
	v1, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, bodyV1, v1.RawContent)
}

// A held object refuses the new body: the job fails at once with the
// reason, and the stored body stays.
func TestSourceKeyResubmitHeldObjectFailsJob(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	j1 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:held", "source": "test"})
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)
	_, err := ts.svc.Store(ownerCtx()).Holds().Place(ownerCtx(), &storage.ObjectHold{
		ObjectID: j1.ResultID, HoldID: "h-replace", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: time.Now(),
	})
	require.NoError(t, err)

	j2 := ingestKeyed(t, ts, map[string]any{"content": bodyV2, "source_key": "doc:held", "source": "test"})
	require.Equal(t, storage.JobFailed, j2.Status)
	assert.Contains(t, j2.Error, "hold")
	assert.Equal(t, 0, j2.RetryCount, "a refusal is not retried")

	v, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, bodyV1, v.RawContent)
}

// --raw under a stored key replaces the body without analysis.
func TestSourceKeyRawResubmitReplacesBody(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	id := postAnalyze(t, ts, map[string]any{"content": bodyV1, "raw": true, "source_key": "doc:raw", "source": "test", "hints": []string{"mine"}})
	id2 := postAnalyze(t, ts, map[string]any{"content": bodyV2, "raw": true, "source_key": "doc:raw", "source": "test", "note": "raw v2"})
	require.Equal(t, id, id2)
	assert.Equal(t, 1, countAll(t, ts))

	v, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, bodyV2, v.RawContent)
	assert.Equal(t, "raw", v.Status)
	assert.Equal(t, "raw v2", v.InboxNote)
	assert.Empty(t, v.Pipeline)
	assert.Contains(t, v.Tags, storage.Tag{Label: "mine", Source: "user", Weight: 1})
	assert.Equal(t, []string{id}, ftsIDs(t, ts, "pangolin", "raw"))
	assert.Empty(t, ftsIDs(t, ts, "aardvark", "raw"))
}

// --raw over an analysed object clears what the pipeline derived from the
// old body and stores it as a fresh raw capture would (status raw, no
// pipeline); the user's tags stay.
func TestSourceKeyRawResubmitClearsDerivedOutput(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	j1 := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:mixed", "source": "test", "hints": []string{"mine"}})
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)
	v1, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	require.NotEmpty(t, v1.Pipeline)
	require.NotEmpty(t, autoTagLabels(v1.Tags))

	id := postAnalyze(t, ts, map[string]any{"content": bodyV2, "raw": true, "source_key": "doc:mixed", "source": "test"})
	require.Equal(t, j1.ResultID, id)
	v, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, bodyV2, v.RawContent)
	assert.Equal(t, storage.ObjectStatusActive, v1.Status)
	assert.Equal(t, "raw", v.Status, "a raw replacement is listed under --status raw")
	assert.Empty(t, v.Pipeline)
	assert.Empty(t, v.Summaries)
	assert.Empty(t, v.Sections)
	assert.Nil(t, v.Graph)
	assert.Empty(t, autoTagLabels(v.Tags))
	assert.Equal(t, []storage.Tag{{Label: "mine", Source: "user", Weight: 1}}, v.Tags)
	assert.Equal(t, []string{id}, ftsIDs(t, ts, "pangolin", "raw"))
	assert.Empty(t, ftsIDs(t, ts, "aardvark", "raw"))
	assert.Empty(t, ftsIDs(t, ts, "aardvark", ""))
}
