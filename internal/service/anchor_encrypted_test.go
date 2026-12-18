package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	encAnchorPage = "https://example.com/sealed"
	encAnchorText = "the retry budget resets whenever a request succeeds"
)

// encAnchorEnv is a service over drv whose submissions are sealed by a
// memory key, and a run function that settles a job through a worker
// wired as dpkms serve wires it (key provider, job scope, set note
// sealer, body replacement when replace).
func encAnchorEnv(t *testing.T, drv storage.StorageDriver) (*Service, func(jobID string, replace bool) *storage.Job) {
	t.Helper()
	return encAnchorEnvSealing(t, drv, true)
}

// encAnchorEnvNoSealer is encAnchorEnv with a worker given no set note
// sealer.
func encAnchorEnvNoSealer(t *testing.T, drv storage.StorageDriver) (*Service, func(jobID string, replace bool) *storage.Job) {
	t.Helper()
	return encAnchorEnvSealing(t, drv, false)
}

func encAnchorEnvSealing(t *testing.T, drv storage.StorageDriver, sealer bool) (*Service, func(jobID string, replace bool) *storage.Job) {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	pipes := pipeline.DefaultRegistry()
	pipes.Upsert("regr", &pipeline.Pipeline{PipelineName: "regr", Steps: []pipeline.PipelineStep{rbTagger()}, Signature: rbSig, Entries: []string{"tagger@1"}})
	svc := NewWithOptions(drv, jobs.NewQueue(drv.Jobs()), pipes, search.NewEngine(drv), "", nil, []Option{WithKeyProvider(kp)}, config.Config{})
	run := func(jobID string, replace bool) *storage.Job {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		pool := jobs.NewWorkerPool(svc.Queue, svc.Pipes, drv, 1, nil, config.JobsConfig{
			PollInterval: 20 * time.Millisecond, StaleTimeout: 30 * time.Minute, MaxRetries: 3, MaxHops: 5,
		})
		pool.SetKeyProvider(kp, nil)
		pool.SetJobScope(svc.JobScope(asSystemCtx))
		if sealer {
			pool.SetPageNoteSealer(svc.SealPageNotesFor)
		}
		if replace {
			pool.SetReplaceBody(svc.ReplaceBodyHook(asSystemCtx))
		}
		go func() {
			for ctx.Err() == nil {
				if got, _ := svc.Queue.Get(ctx, jobID); got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
					cancel()
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
		pool.Start(ctx)
		got, err := svc.Queue.Get(context.Background(), jobID)
		require.NoError(t, err)
		require.NotNil(t, got)
		return got
	}
	return svc, run
}

// submitAndRun submits req as the owner, settles its job if it enqueued
// one, and returns the object it settled on.
func submitAndRun(t *testing.T, svc *Service, run func(string, bool) *storage.Job, req AnalyzeRequest, replace bool) string {
	t.Helper()
	req.Type, req.Pipeline, req.Source, req.SuppliedContent = "text", "regr", encAnchorPage, true
	res, err := svc.AnalyzeSubmission(ownerCtx(), req)
	require.NoError(t, err)
	if res.JobID == "" {
		require.NotEmpty(t, res.ObjectID)
		return res.ObjectID
	}
	return completed(t, run(res.JobID, replace))
}

func completed(t *testing.T, got *storage.Job) string {
	t.Helper()
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	return got.ResultID
}

// enqueueAndRun enqueues job as the owner's capture of the page and
// settles it.
func enqueueAndRun(t *testing.T, svc *Service, run func(string, bool) *storage.Job, job *storage.Job, replace bool) string {
	t.Helper()
	now := time.Now().UTC()
	job.Type, job.Status, job.Source, job.Pipeline = "ingest:text", storage.JobPending, encAnchorPage, "regr"
	job.MaxRetries, job.CreatedAt, job.UpdatedAt = 3, now, now
	require.NoError(t, svc.Queue.Enqueue(context.Background(), job))
	return completed(t, run(job.ID, replace))
}

// assertNoAnchor checks that encrypted object id carries no anchor in
// its metadata and is no highlight of the page.
func assertNoAnchor(t *testing.T, svc *Service, drv storage.StorageDriver, id string) {
	t.Helper()
	stored, err := drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	require.True(t, stored.Encrypted, "fixture: the object is encrypted")
	_, has := stored.Metadata[storage.MetadataAnchor]
	assert.False(t, has, "anchor stored in clear on an encrypted object: %v", stored.Metadata[storage.MetadataAnchor])
	res, err := svc.PageHighlights(ownerCtx(), encAnchorPage, "")
	require.NoError(t, err)
	for _, h := range res.Data {
		assert.NotEqual(t, id, h.ObjectID, "encrypted object returned as a highlight: %+v", h)
	}
}

// RunAnchorNeverOnEncrypted pins that an anchor is never stored on an
// encrypted object, on drv's backend: a plaintext selection capture of
// the text of an encrypted capture, under the same page, carries an
// anchor that would quote the sealed text in clear. With no source key
// it never reaches the encrypted object (whose content hash is keyed):
// it is its own object. Whether it reaches the encrypted object through
// a keyed update whose body is kept, or a keyed update on the pipeline
// path, the capture settles on that object and the anchor is dropped. A job that
// asks for encryption and carries an anchor (refused at submission)
// stores none either.
func RunAnchorNeverOnEncrypted(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	anchor := storage.QuoteAnchor{Exact: "retry budget resets", Prefix: "the ", Suffix: " whenever"}

	t.Run("same text, no source key", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true}, false)
		sel := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Anchor: anchor}, false)
		require.NotEqual(t, enc, sel, "a plaintext capture settled on the encrypted object by its content hash")
		assertNoAnchor(t, svc, drv, enc)
	})

	const key = "page:sealed"
	t.Run("keyed update at submission", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, SourceKey: key}, true)
		sel := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Anchor: anchor, SourceKey: key}, true)
		require.Equal(t, enc, sel, "fixture: the selection updates the encrypted object")
		assertNoAnchor(t, svc, drv, enc)
	})

	for name, replace := range map[string]bool{"keyed job, body kept": true, "keyed job, pipeline path": false} {
		t.Run(name, func(t *testing.T) {
			drv := newDriver(t)
			svc, run := encAnchorEnv(t, drv)
			enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, SourceKey: key}, replace)
			sel := enqueueAndRun(t, svc, run, &storage.Job{ID: "j-keyed-anchor", Payload: encAnchorText, UserSourceKey: key, UserAnchor: anchor}, replace)
			require.Equal(t, enc, sel, "fixture: the selection updates the encrypted object")
			assertNoAnchor(t, svc, drv, enc)
		})
	}

	t.Run("encrypted job carrying an anchor", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		id := enqueueAndRun(t, svc, run, &storage.Job{ID: "j-enc-anchor", Payload: encAnchorText, UserEncrypt: true, UserAnchor: anchor}, false)
		assertNoAnchor(t, svc, drv, id)
	})
}

func TestAnchorNeverOnEncrypted_SQLite(t *testing.T) {
	RunAnchorNeverOnEncrypted(t, storageutil.NewTestDriver)
}
