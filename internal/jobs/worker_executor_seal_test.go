package jobs

import (
	"context"
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// An installed executor does not seal what it runs: a capture asked to
// be encrypted is refused there for good, before anything runs or is
// stored. Nothing lands in clear, under a plain hash or as a plain-keyed
// original, and the job is not retried into the same refusal.
func TestExecutorRefusesEncryptedCapture(t *testing.T) {
	for name, mark := range map[string]func(*storage.Job){
		"encrypt":       func(j *storage.Job) { j.UserEncrypt = true },
		"encrypt scope": func(j *storage.Job) { j.UserEncryptScope = "body" },
	} {
		for kind, binary := range map[string]bool{"text": false, "binary": true} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				driver := storageutil.NewTestDriver(t)
				q := NewQueue(driver.Jobs())
				pipes := builtins.Registry()
				pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())
				pool.SetExecutor(&LocalExecutor{Pipelines: pipes, MaxHops: 5})

				job := makeJob("job-exec-sealed")
				job.Payload = "a private note the user asked to encrypt"
				if binary {
					job.PayloadEncoding = storage.PayloadBase64
					job.Payload = base64.StdEncoding.EncodeToString(originalPNG)
					job.Source = "/tmp/photos/cat.png"
				}
				mark(job)
				require.NoError(t, q.Enqueue(context.Background(), job))
				got := runUntilDone(t, pool, q, job.ID)

				require.Equal(t, storage.JobFailed, got.Status, "an encrypted capture ran on an executor that does not seal")
				assert.Equal(t, 0, got.RetryCount, "the refusal is permanent")
				assert.Contains(t, got.Error, "encrypt")
				assert.Empty(t, got.ResultID)
				_, total, err := driver.Objects().List(context.Background(), storage.ObjectFilter{})
				require.NoError(t, err)
				assert.Zero(t, total, "an object was stored for the encrypted capture")
				blobs, err := driver.Blobs().List(context.Background(), "")
				require.NoError(t, err)
				assert.Empty(t, blobs, "a blob was stored for the encrypted capture")
			})
		}
	}
}

// A capture not asked to be encrypted still runs on the executor.
func TestExecutorRunsPlainCapture(t *testing.T) {
	e := newSubmissionEnv(t)
	e.pool.SetExecutor(&LocalExecutor{Pipelines: e.pool.pipelines, MaxHops: 5})
	got := e.run(t, makeJob("job-exec-plain"))
	assert.NotEmpty(t, got.ResultID)
}
