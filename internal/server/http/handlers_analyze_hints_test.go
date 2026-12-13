package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// postAnalyze posts a JSON body to /api/v1/analyze and returns the job_id,
// or the object_id of a submission settled without a job (the raw path).
func postAnalyze(t *testing.T, ts *testServerBundle, body map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	resp, err := http.Post(ts.URL+"/api/v1/analyze", "application/json", bytes.NewReader(raw))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	var result map[string]string
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
	if raw, _ := body["raw"].(bool); raw {
		require.Empty(t, result["job_id"], "a raw submission enqueues no job")
		require.NotEmpty(t, result["object_id"])
		return result["object_id"]
	}
	require.NotEmpty(t, result["job_id"])
	return result["job_id"]
}

// runWorkerUntilDone drains the bundle's queue with a real WorkerPool until
// the given job reaches a terminal status.
func runWorkerUntilDone(t *testing.T, ts *testServerBundle, jobID string) *storage.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(ownerCtx(), 10*time.Second)
	defer cancel()
	pool := jobs.NewWorkerPool(ts.svc.Queue, ts.svc.Pipes, ts.svc.Store(ownerCtx()), 1, nil, config.JobsConfig{
		PollInterval: 50 * time.Millisecond,
		StaleTimeout: 30 * time.Minute,
		MaxRetries:   3,
		MaxHops:      5,
	})
	// As dpkms serve wires it, as the system: a keyed re-submission with a
	// new body replaces it in place.
	asSystem := func(ctx context.Context) context.Context {
		return sharing.WithViewer(ctx, sharing.Unrestricted)
	}
	pool.SetJobScope(ts.svc.JobScope(asSystem))
	pool.SetReplaceBody(ts.svc.ReplaceBodyHook(asSystem))
	if ts.keys != nil {
		pool.SetKeyProvider(ts.keys, nil)
	}
	go func() {
		for {
			got, _ := ts.svc.Queue.Get(ctx, jobID)
			if got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	pool.Start(ctx)
	got, err := ts.svc.Queue.Get(ownerCtx(), jobID)
	require.NoError(t, err)
	require.NotNil(t, got)
	return got
}

func userAndAutoTags(tags []storage.Tag) (user map[string]bool, auto int) {
	user = map[string]bool{}
	for _, tag := range tags {
		if tag.Source == "user" {
			user[tag.Label] = true
		} else {
			auto++
		}
	}
	return user, auto
}

// TestAnalyzeRawHintsStoredAsUserTagsAndFTSIndexed covers the raw ingest path
// over HTTP: `hints` must decode into AnalyzeRequest.Hints and land on the
// stored object as Source:"user" tags, and the object must be FTS-indexed.
func TestAnalyzeRawHintsStoredAsUserTagsAndFTSIndexed(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	objID := postAnalyze(t, ts, map[string]any{
		"content": "raw ingest about narwhal tusk sensory function",
		"raw":     true,
		"hints":   []string{"a", "b"},
		"source":  "test",
	})

	ctx := ownerCtx()
	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ctx, objID)
	require.NoError(t, err)
	require.NotNil(t, obj)

	assert.Equal(t, "raw", obj.Status)
	require.Len(t, obj.Tags, 2, "both hints must be stored as tags")
	assert.Equal(t, storage.Tag{Label: "a", Source: "user", Weight: 1}, obj.Tags[0])
	assert.Equal(t, storage.Tag{Label: "b", Source: "user", Weight: 1}, obj.Tags[1])

	assert.True(t, obj.FTSIndexed, "raw object must be fts_indexed=true")
	// A raw object is indexed but, like List, only a search that asks
	// for its status reaches it.
	results, err := ts.svc.Store(ownerCtx()).Objects().FTSSearch(ctx, "narwhal", storage.ObjectFilter{Limit: 10, Status: "raw"})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, objID, results[0].ID)
	hidden, err := ts.svc.Store(ownerCtx()).Objects().FTSSearch(ctx, "narwhal", storage.ObjectFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, hidden, "a raw object is not a search hit unless its status is asked for")

	// tag=="a" scoping must work: the tag filter on List sees the user hint.
	objs, _, err := ts.svc.Store(ownerCtx()).Objects().List(ctx, storage.ObjectFilter{Tags: tagfilter.One("a"), Status: "raw"})
	require.NoError(t, err)
	require.Len(t, objs, 1)
	assert.Equal(t, objID, objs[0].ID)
}

// TestAnalyzePipelineHintsSurviveWorkerAndFTSIndexed covers the pipeline
// ingest path over HTTP: hints ride on the job, the worker seeds them as user
// tags, the auto-tagger merges (not overwrites), and the final object is
// FTS-indexed and findable.
func TestAnalyzePipelineHintsSurviveWorkerAndFTSIndexed(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	jobID := postAnalyze(t, ts, map[string]any{
		"content": "pipeline ingest about axolotl limb regeneration and axolotl genomes",
		"hints":   []string{"a", "b"},
		"source":  "test",
	})

	job := runWorkerUntilDone(t, ts, jobID)
	require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)
	require.NotEmpty(t, job.ResultID)

	ctx := ownerCtx()
	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ctx, job.ResultID)
	require.NoError(t, err)

	user, auto := userAndAutoTags(obj.Tags)
	assert.True(t, user["a"] && user["b"], "user hints must survive the pipeline: %+v", obj.Tags)
	assert.NotZero(t, auto, "auto tags must be merged alongside user hints: %+v", obj.Tags)

	assert.True(t, obj.FTSIndexed, "pipeline object must be fts_indexed=true")
	results, err := ts.svc.Store(ownerCtx()).Objects().FTSSearch(ctx, "axolotl", storage.ObjectFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, obj.ID, results[0].ID)

	objs, _, err := ts.svc.Store(ownerCtx()).Objects().List(ctx, storage.ObjectFilter{Tags: tagfilter.One("a")})
	require.NoError(t, err)
	require.Len(t, objs, 1)
	assert.Equal(t, obj.ID, objs[0].ID)
}

// TestAnalyzeRawThenPipelineSameContentStaysFTSIndexed reproduces the
// raw-then-pipeline sequence: the second ingest dedups by content hash and
// takes the Reinforce path. The object must keep its user hints, gain auto
// tags, and still report fts_indexed=true (it remains in objects_fts).
func TestAnalyzeRawThenPipelineSameContentStaysFTSIndexed(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	const content = "capybara social behaviour observed near capybara wallows"
	objID := postAnalyze(t, ts, map[string]any{
		"content": content,
		"raw":     true,
		"hints":   []string{"a"},
		"source":  "test",
	})
	jobID := postAnalyze(t, ts, map[string]any{
		"content": content,
		"hints":   []string{"b"},
		"source":  "test",
	})
	job := runWorkerUntilDone(t, ts, jobID)
	require.Equal(t, storage.JobCompleted, job.Status, "job error: %s", job.Error)
	require.Equal(t, objID, job.ResultID, "same content must reinforce the raw object")

	ctx := ownerCtx()
	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ctx, objID)
	require.NoError(t, err)

	user, auto := userAndAutoTags(obj.Tags)
	assert.True(t, user["a"] && user["b"], "hints from both ingests must be kept: %+v", obj.Tags)
	assert.NotZero(t, auto, "auto tags must be merged: %+v", obj.Tags)

	assert.True(t, obj.FTSIndexed, "reinforced object must stay fts_indexed=true")
	// Reinforce keeps the raw status, so the search asks for it.
	results, err := ts.svc.Store(ownerCtx()).Objects().FTSSearch(ctx, "capybara", storage.ObjectFilter{Limit: 10, Status: "raw"})
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, objID, results[0].ID)
}

// note, data and source_key decode into the request and reach the worker;
// a second submission under the key updates the stored object.
func TestAnalyzeNoteDataSourceKeyUpsertOverHTTP(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	first := postAnalyze(t, ts, map[string]any{
		"content": "http capture body about wombat burrows",
		"source":  "test", "source_key": "youtube:http1",
		"note": "captions", "data": map[string]any{"title": "v1"},
		"mentions": []string{"@channel.wild"},
	})
	j1 := runWorkerUntilDone(t, ts, first)
	require.Equal(t, storage.JobCompleted, j1.Status, "job error: %s", j1.Error)

	second := postAnalyze(t, ts, map[string]any{
		"content": "http capture body about wombat burrows, recaptured",
		"source":  "test", "source_key": "youtube:http1",
		"note": "whisper", "data": map[string]any{"title": "v2"},
	})
	j2 := runWorkerUntilDone(t, ts, second)
	require.Equal(t, storage.JobCompleted, j2.Status, "job error: %s", j2.Error)
	assert.Equal(t, j1.ResultID, j2.ResultID)

	obj, err := ts.svc.Store(ownerCtx()).Objects().Get(ownerCtx(), j1.ResultID)
	require.NoError(t, err)
	assert.Equal(t, "whisper", obj.InboxNote)
	assert.Equal(t, map[string]any{"title": "v2"}, obj.Metadata["data"])
	assert.Equal(t, "youtube:http1", obj.SourceKey)
}

func TestAnalyzeOversizedDataIs400(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	raw, _ := json.Marshal(map[string]any{
		"content": "x", "data": map[string]any{"blob": strings.Repeat("d", 300<<10)},
	})
	for _, path := range []string{"/api/v1/analyze", "/api/v1/pipelines/enqueue"} {
		resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, path)
	}
}

// llm_timeout rides POST /analyze to the job; a value outside 1s-2h or not
// a duration is a 400 and enqueues nothing.
func TestAnalyzeLLMTimeout(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	jobID := postAnalyze(t, ts, map[string]any{"content": "llm timeout body about quokkas", "source": "test", "llm_timeout": "45m"})
	job, err := ts.svc.Queue.Get(ownerCtx(), jobID)
	require.NoError(t, err)
	assert.Equal(t, 45*time.Minute, job.UserLLMTimeout.Duration())

	for _, v := range []string{"500ms", "2h1s", "-1m", "30", "soon"} {
		code, env := postAnalyzeBody(t, ts.URL, "/api/v1/analyze", map[string]any{"content": "bad " + v, "source": "test", "llm_timeout": v})
		assert.Equal(t, http.StatusBadRequest, code, "llm_timeout %q", v)
		assert.Equal(t, "INVALID_REQUEST", env.Error.Code, "llm_timeout %q", v)
	}
}

// raw with llm_timeout is a 400 that says why.
func TestAnalyzeRawRefusesLLMTimeout(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	code, env := postAnalyzeBody(t, ts.URL, "/api/v1/analyze", map[string]any{"content": "raw llmt body", "raw": true, "llm_timeout": "30m"})
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, "INVALID_REQUEST", env.Error.Code)
	assert.Contains(t, env.Error.Message, "raw")
}
