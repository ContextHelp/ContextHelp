package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The item list a container pipeline stages is a work list for the worker:
// the item jobs are enqueued, and the stored container row does not keep it.
func TestFanOutDoesNotStoreStagedItems(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pool := NewWorkerPool(q, builtins.Registry(), driver, 1, nil, defaultTestJobsCfg())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	job := makeJob("container")
	job.Type = "ingest:batch.jsonl"
	job.Pipeline = "batch.jsonl"
	job.Source = "records.jsonl"
	job.Payload = `{"content":"first record"}` + "\n" + `{"content":"second record"}` + "\n"
	require.NoError(t, q.Enqueue(ctx, job))
	go func() {
		for ctx.Err() == nil {
			if got, _ := q.Get(ctx, "container"); got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	pool.Start(ctx)

	got, err := q.Get(context.Background(), "container")
	require.NoError(t, err)
	require.Equal(t, storage.JobCompleted, got.Status, got.Error)

	jobs, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 10})
	require.NoError(t, err)
	var items int
	for _, j := range jobs {
		if j.Type == "ingest:feed_item" {
			items++
		}
	}
	require.Equal(t, 2, items, "both staged items are enqueued")

	stored, err := driver.Objects().Get(context.Background(), got.ResultID)
	require.NoError(t, err)
	require.NotContains(t, stored.Metadata, storageutil.MetadataItemsToEnqueueKey)
}
