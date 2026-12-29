package jobs

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// repairIngest ingests one capture, the embedding model answering answer, on
// a pool with a migration runner or without one.
func repairIngest(t *testing.T, answer string, runner bool) (storage.StorageDriver, *embeddingtest.OllamaStub, *storage.Job) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	stub := embeddingtest.NewOllamaStub(t)
	stub.Answer(answer)
	model := stub.Model("stub-embed@1", true)
	reg, err := registry.ForDriver(driver)
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(context.Background(), model, true); err != nil {
		t.Fatal(err)
	}
	indexed(t, driver.Embeddings(), model)
	pipes, err := builtins.ConfiguredRegistryWithOpts(builtins.BuildOpts{
		Models: embeddingtest.Models{model},
		Resolver: embeddings.NewProviderResolver(&embeddings.Resolver{
			LookupEnv: func(string) (string, bool) { return "", false },
		}),
		Embeddings: driver.Embeddings(),
	})
	if err != nil {
		t.Fatal(err)
	}
	q := NewQueue(driver.Jobs())
	job := makeJob("job-repair")
	job.Payload, job.Pipeline = numbatBody, "text.long"
	if err := q.Enqueue(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	pool := NewWorkerPool(q, pipes, driver, 1, nil, defaultTestJobsCfg())
	if runner {
		pool.Handle(migrate.JobType, func(context.Context, *storage.Job) (string, error) { return "", nil })
	}
	got := runUntilDone(t, pool, q, job.ID)
	requireCompleted(t, got)
	return driver, stub, got
}

// An ingest whose embedding fails completes and queues the object; one
// that embeds queues nothing.
func TestWorker_FailedEmbeddingIsQueuedForRepair(t *testing.T) {
	for _, answer := range []string{embeddingtest.AnswerZero, embeddingtest.AnswerError, embeddingtest.AnswerVector} {
		t.Run(answer, func(t *testing.T) {
			driver, stub, got := repairIngest(t, answer, true)
			model := stub.Model("stub-embed@1", true)

			list, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Type: migrate.JobType})
			if err != nil {
				t.Fatal(err)
			}
			if answer == embeddingtest.AnswerVector {
				if len(list) != 0 || len(stub.Inputs()) != 1 {
					t.Fatalf("jobs %d, embed calls %d, want 0 and 1", len(list), len(stub.Inputs()))
				}
				return
			}
			if len(list) != 1 || list[0].Status != storage.JobPending || list[0].RunAfter == nil {
				t.Fatalf("want one delayed repair job, got %d", len(list))
			}
			req, err := migrate.Decode(list[0].Payload)
			if err != nil {
				t.Fatal(err)
			}
			if req.ModelID != model.ModelID || len(req.Objects) != 1 || req.Objects[0] != got.ResultID {
				t.Fatalf("repair %+v, want %s for %s", req, got.ResultID, model.ModelID)
			}
		})
	}
}

// A pool with no migration runner queues no repair, and puts back one it
// claims instead of failing it.
func TestWorker_WithoutRunnerLeavesRepairsAlone(t *testing.T) {
	driver, _, _ := repairIngest(t, embeddingtest.AnswerError, false)
	ctx := context.Background()
	if list, _, err := driver.Jobs().List(ctx, storage.JobFilter{Type: migrate.JobType}); err != nil || len(list) != 0 {
		t.Fatalf("%d repair jobs queued, %v; want none", len(list), err)
	}
	q := NewQueue(driver.Jobs())
	payload, err := migrate.Request{ModelID: "stub-embed@1", Objects: []string{"obj"}}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	job, err := q.EnqueueTask(ctx, migrate.JobType, payload, 3)
	if err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	pool := NewWorkerPool(q, builtins.Registry(), driver, 1, nil, defaultTestJobsCfg())
	for i := range 2 {
		q.SetClock(func() time.Time { return time.Now().Add(time.Duration(2*i) * time.Minute) })
		if !pool.runOne(ctx, ctx) {
			t.Fatal("nothing claimed")
		}
	}
	if n := strings.Count(logs.String(), noRunnerNote); n != 1 {
		t.Fatalf("reason logged %d times, want once", n)
	}
	got, err := q.Get(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != storage.JobPending || got.RunAfter == nil || got.RetryCount != 0 {
		t.Fatalf("job %s, run after %v, retries %d, error %q; want put back", got.Status, got.RunAfter, got.RetryCount, got.Error)
	}
	if got.Error != noRunnerNote {
		t.Fatalf("log line %q does not say why the job waits", got.Error)
	}

	// A pool that has the runner takes the reason away again.
	q.SetClock(func() time.Time { return time.Now().Add(2 * time.Minute) })
	pool.Handle(migrate.JobType, func(context.Context, *storage.Job) (string, error) { return "", nil })
	if !pool.runOne(ctx, ctx) {
		t.Fatal("nothing claimed")
	}
	if got, err = q.Get(ctx, job.ID); err != nil || got.Status != storage.JobCompleted || got.Error != "" {
		t.Fatalf("job %s, log line %q, %v; want completed without one", got.Status, got.Error, err)
	}
}
