package jobs

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// runContainer ingests a two-record batch.jsonl container on a pool
// running exec (the local executor when nil) and returns the settled job
// and the store.
func runContainer(t *testing.T, exec PipelineExecutor) (*storage.Job, storage.StorageDriver) {
	t.Helper()
	return runContainerScoped(t, exec, "")
}

// runContainerScoped is runContainer with the container admitted under
// scope ("" for none).
func runContainerScoped(t *testing.T, exec PipelineExecutor, scope string) (*storage.Job, storage.StorageDriver) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	q := NewQueue(driver.Jobs())
	pool := NewWorkerPool(q, builtins.Registry(), driver, 1, nil, defaultTestJobsCfg())
	if exec != nil {
		pool.SetExecutor(exec)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	job := makeJob("container")
	job.Type = "ingest:batch.jsonl"
	job.Pipeline = "batch.jsonl"
	job.Source = "records.jsonl"
	job.Payload = `{"content":"first record"}` + "\n" + `{"content":"second record"}` + "\n"
	job.AdmissionScope = scope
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
	return got, driver
}

func countItemJobs(t *testing.T, driver storage.StorageDriver) int {
	t.Helper()
	jobs, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 10})
	require.NoError(t, err)
	var items int
	for _, j := range jobs {
		if j.Type == "ingest:feed_item" {
			items++
		}
	}
	return items
}

// The item list a container pipeline stages is a work list for the worker:
// the item jobs are enqueued, and the stored container row does not keep it.
func TestFanOutDoesNotStoreStagedItems(t *testing.T) {
	got, driver := runContainer(t, nil)
	require.Equal(t, storage.JobCompleted, got.Status, got.Error)
	require.Equal(t, 2, countItemJobs(t, driver), "both staged items are enqueued")

	stored, err := driver.Objects().Get(context.Background(), got.ResultID)
	require.NoError(t, err)
	require.NotContains(t, stored.Metadata, storageutil.MetadataItemsToEnqueueKey)
}

// The item jobs a container fans out count toward the pending share of
// the scope the container was admitted under; a container admitted
// under none fans out items under none.
func TestFanOutItemsInheritAdmissionScope(t *testing.T) {
	for _, scope := range []string{"principal:prn_a", ""} {
		got, driver := runContainerScoped(t, nil, scope)
		require.Equal(t, storage.JobCompleted, got.Status, got.Error)
		jobs, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 10})
		require.NoError(t, err)
		items := 0
		for _, j := range jobs {
			if j.Type != "ingest:feed_item" {
				continue
			}
			items++
			require.Equal(t, scope, j.AdmissionScope, "item job %s", j.ID)
		}
		require.Equal(t, 2, items)
	}
}

// viaJSON runs the pipeline locally, then hands the draft back as a pod
// does: through JSON, where the staged list decodes as a list of maps.
type viaJSON struct {
	inner  *LocalExecutor
	mutate func(*storage.KnowledgeObject)
}

func (v viaJSON) Execute(ctx context.Context, job *storage.Job) (*storage.KnowledgeObject, error) {
	d, err := v.inner.Execute(ctx, job)
	if err != nil {
		return nil, err
	}
	if v.mutate != nil {
		v.mutate(d)
	}
	raw, err := json.Marshal(DraftJobResult{Draft: d})
	if err != nil {
		return nil, err
	}
	var out DraftJobResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Draft, nil
}

// A draft that came back from a pod fans out as a local one does.
func TestFanOutItemsFromPodDraft(t *testing.T) {
	exec := viaJSON{inner: &LocalExecutor{Pipelines: builtins.Registry(), MaxHops: 5}}
	got, driver := runContainer(t, exec)
	require.Equal(t, storage.JobCompleted, got.Status, got.Error)
	require.Equal(t, 2, countItemJobs(t, driver), "items of a JSON-decoded draft are enqueued")
	stored, err := driver.Objects().Get(context.Background(), got.ResultID)
	require.NoError(t, err)
	require.NotContains(t, stored.Metadata, storageutil.MetadataItemsToEnqueueKey)
}

// A staged list of a shape no step writes fails the job: the items are
// not dropped silently.
func TestFanOutMalformedStagedItemsFailsJob(t *testing.T) {
	exec := viaJSON{
		inner: &LocalExecutor{Pipelines: builtins.Registry(), MaxHops: 5},
		mutate: func(d *storage.KnowledgeObject) {
			if _, ok := d.Metadata[storageutil.MetadataItemsToEnqueueKey]; ok {
				d.Metadata[storageutil.MetadataItemsToEnqueueKey] = "oops"
			}
		},
	}
	got, driver := runContainer(t, exec)
	require.Equal(t, storage.JobFailed, got.Status)
	require.Contains(t, got.Error, "fan-out")
	require.Zero(t, countItemJobs(t, driver))
}

// An item the row no longer stores cannot refuse the container: NUL in a
// staged item is the item job's concern, not the container's.
func TestStagedItemWithNULDoesNotRefuseContainer(t *testing.T) {
	exec := viaJSON{
		inner: &LocalExecutor{Pipelines: builtins.Registry(), MaxHops: 5},
		mutate: func(d *storage.KnowledgeObject) {
			// Item jobs run on this executor too: only the container stages.
			if items, ok := d.Metadata[storageutil.MetadataItemsToEnqueueKey].([]map[string]any); ok {
				items[0]["title"] = "bad\x00title"
			}
		},
	}
	got, _ := runContainer(t, exec)
	require.Equal(t, storage.JobCompleted, got.Status, got.Error)
}
