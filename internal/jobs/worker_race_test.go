package jobs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A create that lost the unique index to an object the submitter cannot
// see does not reinforce it nor answer with it: the job is retried, with
// an error that names no object, and its next run follows the held-hash
// chain as a first run does. A winner the submitter sees is reinforced.
func TestSettleCreateRace_HiddenWinnerIsRetried(t *testing.T) {
	for name, hidden := range map[string]bool{"hidden winner": true, "visible winner": false} {
		t.Run(name, func(t *testing.T) {
			pool, driver := partOfEnv(t)
			pool.SetJobScope(func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
				if hidden {
					return ctx, hiddenObjectsDriver{driver}, nil
				}
				return ctx, driver, nil
			})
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
			if hidden {
				assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount, "the hidden winner was reinforced")
				assert.NotEqual(t, storage.JobCompleted, got.Status, "the job answered with the hidden winner")
				assert.NotEqual(t, "po-item", got.ResultID)
				assert.NotContains(t, got.Error, "po-item")
				return
			}
			assert.Equal(t, before.ReinforcementCount+1, after.ReinforcementCount)
			assert.Equal(t, "po-item", got.ResultID)
		})
	}
}

// winnerLookupDriver answers every content-hash lookup with err (nil
// for "no object"), as a transient read error or a winner not yet
// readable does.
type winnerLookupDriver struct {
	storage.StorageDriver
	err error
}

func (d winnerLookupDriver) Objects() storage.ObjectStore {
	return winnerLookup{d.StorageDriver.Objects(), d.err}
}

type winnerLookup struct {
	storage.ObjectStore
	err error
}

func (w winnerLookup) GetByContentHash(context.Context, string, string) (*storage.KnowledgeObject, error) {
	return nil, w.err
}

// A principal's create that lost the race to a winner it could not look
// up (the lookup failed, or found nothing yet) is retried: the winner,
// maybe hidden from it, is neither reinforced nor the answer, and the
// error names no object. A job with no principal sees every object and
// still reinforces the winner.
func TestSettleCreateRace_UnprovenWinnerIsRetried(t *testing.T) {
	for name, tc := range map[string]struct {
		err       error
		principal string
	}{
		"lookup fails":                   {err: errors.New("database is locked"), principal: "prn_w"},
		"winner not found":               {err: storage.ErrNotFound, principal: "prn_w"},
		"winner not found, no error":     {principal: "prn_w"},
		"lookup fails, no principal":     {err: errors.New("database is locked")},
		"winner not found, no principal": {err: storage.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			_, driver := partOfEnv(t)
			pool, _ := processPool(winnerLookupDriver{driver, tc.err}, 1)
			pool.SetJobScope(func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
				return ctx, hiddenObjectsDriver{driver}, nil
			})
			now := time.Now().UTC()
			job := &storage.Job{ID: "race-job", Type: "ingest:text", Payload: "x", UserPrincipal: tc.principal,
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
			if tc.principal == "" {
				assert.Equal(t, before.ReinforcementCount+1, after.ReinforcementCount)
				assert.Equal(t, "po-item", got.ResultID)
				return
			}
			assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount, "an unproven winner was reinforced")
			assert.NotEqual(t, storage.JobCompleted, got.Status, "the job answered with an unproven winner")
			assert.NotEqual(t, "po-item", got.ResultID)
			assert.NotContains(t, got.Error, "po-item")
		})
	}
}

// A principal's create that lost the race on a draft with no content
// hash (the source key's unique index, a winner its keyed lookup did not
// find yet) is retried, as an unproven winner is: there is no hash to
// reinforce by, and the next run's keyed lookup finds the winner, or not,
// as a first run does. The error names no object.
func TestSettleCreateRace_NoHashIsRetried(t *testing.T) {
	pool, driver := partOfEnv(t)
	pool.SetJobScope(func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
		return ctx, hiddenObjectsDriver{driver}, nil
	})
	now := time.Now().UTC()
	job := &storage.Job{ID: "race-job", Type: "ingest:text", Payload: "x", UserPrincipal: "prn_w",
		Status: storage.JobRunning, MaxRetries: 3, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, driver.Jobs().Create(context.Background(), job))

	draft := &storage.KnowledgeObject{ID: "race-draft", Type: "text", CreatedAt: now, UpdatedAt: now}
	pool.settleCreateRace(context.Background(), job, draft, 1)

	got, err := driver.Jobs().Get(context.Background(), "race-job")
	require.NoError(t, err)
	assert.Equal(t, storage.JobPending, got.Status, "a create race with no hash was not retried: %s", got.Error)
	assert.Equal(t, 1, got.RetryCount)
	assert.Empty(t, got.ResultID)
}

// A principal's create race lost to a hidden winner is retried while it
// has retries left (MaxRetries counts retries: the store requeues while
// retry_count < max_retries), and fails the job on the run that has none
// left. Either way the winner is not reinforced nor the answer, and the
// error names no object.
func TestSettleCreateRace_HiddenWinnerOutOfRetriesFails(t *testing.T) {
	for name, tc := range map[string]struct {
		retryCount int
		status     storage.JobStatus
	}{
		"one retry left":  {retryCount: 2, status: storage.JobPending},
		"no retries left": {retryCount: 3, status: storage.JobFailed},
	} {
		t.Run(name, func(t *testing.T) {
			pool, driver := partOfEnv(t)
			pool.SetJobScope(func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
				return ctx, hiddenObjectsDriver{driver}, nil
			})
			now := time.Now().UTC()
			job := &storage.Job{ID: "race-job", Type: "ingest:text", Payload: "x", UserPrincipal: "prn_w",
				Status: storage.JobRunning, MaxRetries: 3, RetryCount: tc.retryCount, CreatedAt: now, UpdatedAt: now}
			require.NoError(t, driver.Jobs().Create(context.Background(), job))
			before, err := driver.Objects().Get(context.Background(), "po-item")
			require.NoError(t, err)

			draft := &storage.KnowledgeObject{ID: "race-draft", Type: "text", ContentHash: "sha256:po-item", CreatedAt: now, UpdatedAt: now}
			pool.settleCreateRace(context.Background(), job, draft, 1)

			after, err := driver.Objects().Get(context.Background(), "po-item")
			require.NoError(t, err)
			got, err := driver.Jobs().Get(context.Background(), "race-job")
			require.NoError(t, err)
			assert.Equal(t, tc.status, got.Status)
			if tc.status == storage.JobFailed {
				assert.Equal(t, raceLostReason, got.Error, "the final error is not the race reason")
			}
			assert.NotContains(t, got.Error, "po-item")
			assert.Empty(t, got.ResultID)
			assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount, "the hidden winner was reinforced")
		})
	}
}
