package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A job with a submitting principal on a pool with no job scope cannot
// be looked at as that principal sees the store: it is refused for good,
// before its pipeline runs, and never treated as seeing every object.
// Nothing is stored and the object holding its content is not reinforced.
func TestPrincipalJobWithoutJobScopeIsRefused(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	pool, q := processPool(driver, 1)
	held := makeJob("job-held")
	held.Payload = "content another principal holds"
	require.NoError(t, q.Enqueue(context.Background(), held))
	first := runUntilDone(t, pool, q, held.ID)
	require.Equal(t, storage.JobCompleted, first.Status, first.Error)
	before, err := driver.Objects().Get(context.Background(), first.ResultID)
	require.NoError(t, err)

	job := makeJob("job-no-scope")
	job.Payload = held.Payload
	job.UserPrincipal = "prn_w"
	require.NoError(t, q.Enqueue(context.Background(), job))
	got := runUntilDone(t, pool, q, job.ID)

	require.Equal(t, storage.JobFailed, got.Status, "a principal's job ran with no job scope")
	assert.Equal(t, 0, got.RetryCount, "the refusal is permanent")
	assert.Contains(t, got.Error, "job scope")
	assert.Empty(t, got.ResultID)
	assert.NotContains(t, got.Error, before.ID)
	after, err := driver.Objects().Get(context.Background(), before.ID)
	require.NoError(t, err)
	assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount, "the holder was reinforced for the principal")
	_, total, err := driver.Objects().List(context.Background(), storage.ObjectFilter{})
	require.NoError(t, err)
	assert.Equal(t, 1, total, "an object was stored for the principal")
}

// A content-hash match checked for a principal's job on a pool with no
// job scope is not taken as visible: the job is refused for good, the
// winner of its create race is not reinforced nor its answer, and the
// error names no object.
func TestSettleCreateRace_NoJobScopeFailsClosed(t *testing.T) {
	pool, driver := partOfEnv(t)
	now := time.Now().UTC()
	job := &storage.Job{ID: "race-job", Type: "ingest:text", Payload: "x", UserPrincipal: "prn_w",
		Status: storage.JobRunning, MaxRetries: 3, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, driver.Jobs().Create(context.Background(), job))
	before, err := driver.Objects().Get(context.Background(), "po-item")
	require.NoError(t, err)

	draft := &storage.KnowledgeObject{ID: "race-draft", Type: "text", ContentHash: "sha256:po-item", CreatedAt: now, UpdatedAt: now}
	pool.settleCreateRace(context.Background(), job, draft, 1)

	after, err := driver.Objects().Get(context.Background(), "po-item")
	require.NoError(t, err)
	got, err := driver.Jobs().Get(context.Background(), "race-job")
	require.NoError(t, err)
	assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount, "the winner was reinforced with no job scope")
	assert.Equal(t, storage.JobFailed, got.Status)
	assert.Equal(t, 0, got.RetryCount, "the refusal is permanent")
	assert.NotEqual(t, "po-item", got.ResultID)
	assert.Contains(t, got.Error, "job scope")
	assert.NotContains(t, got.Error, "po-item")
}
