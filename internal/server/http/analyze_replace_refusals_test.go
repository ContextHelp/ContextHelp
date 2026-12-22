package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// newKeyedServerBundle is newTestServerBundle with a key provider, so
// per-capture encryption works.
func newKeyedServerBundle(t *testing.T) *testServerBundle {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	driver := storageutil.NewTestDriver(t)
	svc := service.NewWithOptions(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil,
		[]service.Option{service.WithKeyProvider(kp)})
	return &testServerBundle{Server: httptest.NewServer(NewRouter(svc, false, nil)), svc: svc}
}

// seedWithOriginal stores, under key, an object that keeps a captured
// binary original.
func seedWithOriginal(t *testing.T, ts *testServerBundle, key string) string {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	obj := &storage.KnowledgeObject{ID: "obj-orig-" + key, Type: "image", RawContent: "ocr text of the scan", Pipeline: "text.short",
		SourceKey: key, Source: "test", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, blob.AttachOriginal(obj, blob.Original{Key: "orig-" + key, ContentType: "image/png"}, ""))
	require.NoError(t, ts.svc.Store(ownerCtx()).Objects().Create(ownerCtx(), obj))
	return obj.ID
}

// A raw re-submission the stored object refuses answers 409, with the
// upper-case code convention: OBJECT_HELD for a hold, CONFLICT for an
// encrypted body it would replace, a captured original, or --encrypt on a
// replaced body. Nothing is written.
func TestAnalyzeRawReplaceRefusalsAre409(t *testing.T) {
	t.Run("held", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		id := postAnalyze(t, ts, map[string]any{"content": bodyV1, "raw": true, "source_key": "k:held", "source": "test"})
		_, err := ts.svc.Store(ownerCtx()).Holds().Place(ownerCtx(), &storage.ObjectHold{
			ObjectID: id, HoldID: "h1", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: time.Now(),
		})
		require.NoError(t, err)
		status, env := postAnalyzeBody(t, ts.URL, "/api/v1/analyze", map[string]any{"content": bodyV2, "raw": true, "source_key": "k:held", "source": "test"})
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "OBJECT_HELD", env.Error.Code)
		assertBody(t, ts, id, bodyV1)
	})
	t.Run("encrypt requested", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		id := postAnalyze(t, ts, map[string]any{"content": bodyV1, "raw": true, "source_key": "k:enc", "source": "test"})
		status, env := postAnalyzeBody(t, ts.URL, "/api/v1/analyze", map[string]any{"content": bodyV2, "raw": true, "encrypt": true, "source_key": "k:enc", "source": "test"})
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "CONFLICT", env.Error.Code)
		assertBody(t, ts, id, bodyV1)
	})
	t.Run("original", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		id := seedWithOriginal(t, ts, "k:orig")
		status, env := postAnalyzeBody(t, ts.URL, "/api/v1/analyze", map[string]any{"content": bodyV2, "raw": true, "source_key": "k:orig", "source": "test"})
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "CONFLICT", env.Error.Code)
		assertBody(t, ts, id, "ocr text of the scan")
	})
	t.Run("encrypted body differs", func(t *testing.T) {
		ts := newKeyedServerBundle(t)
		defer ts.Close()
		id := postAnalyze(t, ts, map[string]any{"content": bodyV1, "raw": true, "encrypt": true, "source_key": "k:sealed", "source": "test"})
		before, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
		require.NoError(t, err)
		status, env := postAnalyzeBody(t, ts.URL, "/api/v1/analyze", map[string]any{"content": bodyV2, "raw": true, "source_key": "k:sealed", "source": "test"})
		assert.Equal(t, http.StatusConflict, status)
		assert.Equal(t, "CONFLICT", env.Error.Code)
		after, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
		require.NoError(t, err)
		assert.Equal(t, before.ChangeSeq, after.ChangeSeq)
	})
}

func assertBody(t *testing.T, ts *testServerBundle, id, body string) {
	t.Helper()
	got, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, body, got.RawContent)
}

// Through the worker: an encrypted keyed object takes the same plaintext
// again with a new note (the note lands sealed, the sealed body stays); another
// body fails the job at once, nothing written.
func TestSourceKeyResubmitEncryptedObject(t *testing.T) {
	ts := newKeyedServerBundle(t)
	defer ts.Close()
	id := postAnalyze(t, ts, map[string]any{"content": bodyV1, "raw": true, "encrypt": true, "source_key": "doc:sealed", "source": "test"})
	sealed, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	require.True(t, sealed.Encrypted)

	j := ingestKeyed(t, ts, map[string]any{"content": bodyV1, "source_key": "doc:sealed", "source": "test", "note": "same body, new note"})
	require.Equal(t, storage.JobCompleted, j.Status, "job error: %s", j.Error)
	require.Equal(t, id, j.ResultID)
	got, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.NotContains(t, got.InboxNote, "new note", "note stored in clear on an encrypted object")
	assert.Equal(t, sealed.RawContent, got.RawContent)
	opened := *got
	require.NoError(t, ts.svc.DecryptObject(ownerCtx(), &opened))
	assert.Equal(t, "same body, new note", opened.InboxNote)

	j2 := ingestKeyed(t, ts, map[string]any{"content": bodyV2, "source_key": "doc:sealed", "source": "test"})
	require.Equal(t, storage.JobFailed, j2.Status)
	assert.Contains(t, j2.Error, "encrypted")
	assert.Equal(t, 0, j2.RetryCount)
	got2, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, got.ChangeSeq, got2.ChangeSeq)
}

// Through the worker: an object that keeps a captured original refuses a
// text body; the job fails at once.
func TestSourceKeyResubmitObjectWithOriginalFailsJob(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	id := seedWithOriginal(t, ts, "doc:orig")

	j := ingestKeyed(t, ts, map[string]any{"content": bodyV2, "source_key": "doc:orig", "source": "test"})
	require.Equal(t, storage.JobFailed, j.Status)
	assert.Contains(t, j.Error, "original")
	assert.Equal(t, 0, j.RetryCount)
	assertBody(t, ts, id, "ocr text of the scan")
}

// A container export re-submitted under its key is no body replacement:
// the export's pipeline runs as before and the job settles on the stored
// container with the caller's note, never refused. (The stored export is
// not replaced.)
func TestSourceKeyResubmitContainerExportRunsPipeline(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	exportV1 := `{"content":"A sugar glider nested in the box.","source":"survey:1"}` + "\n"
	exportV2 := exportV1 + `{"content":"The wallaby joey left the pouch.","source":"survey:2"}` + "\n"

	j1 := ingestKeyed(t, ts, map[string]any{"content": exportV1, "pipeline": "batch.jsonl", "source_key": "export:1", "source": "records.jsonl"})
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)

	j2 := ingestKeyed(t, ts, map[string]any{"content": exportV2, "pipeline": "batch.jsonl", "source_key": "export:1", "source": "records.jsonl", "note": "second export"})
	require.Equal(t, storage.JobCompleted, j2.Status, "a container re-submission was refused: %s", j2.Error)
	require.Equal(t, j1.ResultID, j2.ResultID)
	got, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "second export", got.InboxNote)
}

// A URL submitted as type auto resolves to a pipeline that fetches it: a
// keyed re-submission of it is no body replacement, whatever the job type
// says, and the stored object is left for the pipeline path.
func TestSourceKeyResubmitURLWithAutoIsNotABody(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	now := time.Now().UTC().Truncate(time.Second)
	stored := &storage.KnowledgeObject{ID: "obj-url", Type: "url", RawContent: "the page as fetched", Pipeline: "url.generic",
		SourceKey: "page:1", Source: "https://example.com/a", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, ts.svc.Store(ownerCtx()).Objects().Create(ownerCtx(), stored))

	jobID := postAnalyze(t, ts, map[string]any{"content": "https://example.com/a", "type": "auto", "source": "https://example.com/a", "source_key": "page:1"})
	job, err := ts.svc.Queue.Get(ownerCtx(), jobID)
	require.NoError(t, err)
	require.NotEqual(t, "ingest:url", job.Type, "fixture: the job type does not say url")

	out, err := ts.svc.ReplaceBody(ownerCtx(), stored.ID, storageutil.BodyReplacement{Content: "https://example.com/a", Pipeline: job.Pipeline})
	require.NoError(t, err)
	assert.Equal(t, storageutil.NotABody, out, "pipeline %q", job.Pipeline)
	assertBody(t, ts, stored.ID, "the page as fetched")
}
