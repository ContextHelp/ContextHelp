package jobs

import (
	"context"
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
