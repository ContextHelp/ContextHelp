package migrate_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// hold blocks the stub's first call whose input contains text until the
// returned release func is called; reached is closed once it arrives.
func (e *stubEnv) hold(t *testing.T, text string) (reached chan struct{}, release func()) {
	t.Helper()
	reached, free := make(chan struct{}), make(chan struct{})
	var first, freed sync.Once
	e.stub.AnswerBy(func(in string) string {
		if strings.Contains(in, text) {
			first.Do(func() {
				close(reached)
				<-free
			})
		}
		return embeddingtest.AnswerVector
	})
	release = func() { freed.Do(func() { close(free) }) }
	t.Cleanup(release)
	return reached, release
}

// dueRepair creates a repair job for ids that is due now.
func (e *stubEnv) dueRepair(t *testing.T, jobID string, ids ...string) {
	t.Helper()
	payload, err := migrate.Request{ModelID: stubID, Objects: ids}.Encode()
	if err != nil {
		t.Fatal(err)
	}
	e.createJob(t, jobID, migrate.JobType, payload)
}

func (e *stubEnv) createJob(t *testing.T, id, jobType, payload string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	if err := e.drv.Jobs().Create(context.Background(), &storage.Job{
		ID: id, Type: jobType, Status: storage.JobPending, Payload: payload,
		MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

// Repairs that cannot run yet hold no worker: while a migration has the
// runner, they are put back without spending a retry and other jobs run.
func TestRepair_BusyRunnerHoldsNoWorker(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat")
		reached, release := e.hold(t, "numbat")

		r := e.repairer()
		pool := jobs.NewWorkerPool(jobs.NewQueue(drv.Jobs()), pipeline.DefaultRegistry(), drv, 2, nil,
			config.JobsConfig{PollInterval: 10 * time.Millisecond, StaleTimeout: time.Hour, MaxRetries: 3, MaxHops: 5})
		pool.Handle(migrate.JobType, r.Handle)
		pool.Handle("noop", func(context.Context, *storage.Job) (string, error) { return "", nil })

		payload, err := migrate.Request{ModelID: stubID}.Encode()
		if err != nil {
			t.Fatal(err)
		}
		e.createJob(t, "operator", migrate.JobType, payload)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); _ = pool.Start(ctx) }()
		t.Cleanup(func() { release(); cancel(); <-done })
		<-reached

		e.dueRepair(t, "repair-1", "obj-1")
		e.dueRepair(t, "repair-2", "obj-1")
		e.createJob(t, "ingest", "noop", "")
		job := func(id string) *storage.Job {
			j, err := drv.Jobs().Get(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			return j
		}
		eventually(t, "the other job never ran: repairs hold the workers", func() bool {
			return job("ingest").Status == storage.JobCompleted
		})
		for _, id := range []string{"repair-1", "repair-2"} {
			eventually(t, id+" not put back", func() bool { return job(id).Status == storage.JobPending })
			if j := job(id); j.RetryCount != 0 || j.RunAfter == nil {
				t.Errorf("%s: retries %d, run after %v; want 0 and a later time", id, j.RetryCount, j.RunAfter)
			}
		}
	})
}

// An operator migration queued behind a repair run waits for the object in
// flight, not for the rest of the repair.
func TestRepair_YieldsToAMigration(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		ids := []string{"obj-1", "obj-2", "obj-3"}
		for _, id := range ids {
			e.object(t, id, "text "+id)
		}
		reached, release := e.hold(t, "obj-1")
		e.queue(t, ids...)
		r := e.repairer()

		repaired := make(chan struct{})
		go func() { defer close(repaired); e.runDue(t, r) }()
		<-reached
		migrated := make(chan error, 1)
		go func() {
			_, err := r.Run(context.Background(), "operator", migrate.Request{ModelID: stubID})
			migrated <- err
		}()
		time.Sleep(200 * time.Millisecond) // let Run reach the runner's lock
		release()
		<-repaired
		if err := <-migrated; err != nil {
			t.Fatal(err)
		}
		_, req := e.only(t)
		if !slices.Equal(req.Objects, []string{"obj-2", "obj-3"}) || req.Attempt != 0 || len(req.Tries) != 0 {
			t.Fatalf("left %v attempt %d tries %v, want obj-2 and obj-3 untried", req.Objects, req.Attempt, req.Tries)
		}
	})
}

// Captures failing while a repair runs do not start the delays again: they
// grow, and the objects are given up after the eighth run.
func TestRepair_CapturesDuringARunDoNotResetTheDelay(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		var logs strings.Builder
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		e := newStubEnv(t, drv)
		e.object(t, "old", "numbat")
		e.queue(t, "old")
		captured := false
		var next string
		e.stub.AnswerBy(func(string) string {
			if !captured {
				captured = true
				e.queue(t, next)
			}
			return embeddingtest.AnswerError
		})

		delays := []time.Duration{4 * time.Minute, 16 * time.Minute, 64 * time.Minute, 256 * time.Minute, 6 * time.Hour, 6 * time.Hour, 6 * time.Hour}
		for run, want := range delays {
			captured, next = false, fmt.Sprintf("new-%d", run)
			e.object(t, next, "quokka")
			e.runDue(t, e.repairer())
			job, req := e.only(t)
			requireDelay(t, job, want)
			if !slices.Contains(req.Objects, "old") || !slices.Contains(req.Objects, next) {
				t.Fatalf("run %d: objects %v", run+1, req.Objects)
			}
		}
		captured = true
		for runs := 0; !strings.Contains(logs.String(), "gave up"); runs++ {
			if runs > 30 {
				t.Fatal("never gives up")
			}
			e.runDue(t, e.repairer())
		}
	})
}

// racingJobs runs after once, between a List and what the caller does with
// it: the write of another process.
type racingJobs struct {
	storage.JobStore
	after func()
}

func (r *racingJobs) List(ctx context.Context, f storage.JobFilter) ([]*storage.Job, int, error) {
	list, n, err := r.JobStore.List(ctx, f)
	if f.Status == storage.JobPending && r.after != nil {
		after := r.after
		r.after = nil
		after()
	}
	return list, n, err
}

// Two processes adding to the pending job at once lose neither's object.
func TestRepair_AnotherProcessAddsAnObject(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.queue(t, "first")
		job, req := e.only(t)
		racing := &racingJobs{JobStore: drv.Jobs(), after: func() {
			req.Objects = append(req.Objects, "theirs")
			payload, err := req.Encode()
			if err != nil {
				t.Error(err)
			}
			if ok, err := drv.Jobs().ReplacePendingPayload(context.Background(), job.ID, payload, "", ""); !ok || err != nil {
				t.Errorf("other process: %v, %v", ok, err)
			}
		}}
		migrate.QueueRepair(context.Background(), racing, "mine", failedDraft(stubID), nil)
		requireWaiting(t, drv, 3)
	})
}

// failingObjects fails to load one object.
type failingObjects struct {
	storage.ObjectStore
	bad string
}

func (f failingObjects) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	if id == f.bad {
		return nil, errors.New("disk on fire")
	}
	return f.ObjectStore.Get(ctx, id)
}

// A storage error on one object fails that object; the run goes on.
func TestRepair_StorageErrorFailsOnlyThatObject(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "bad", "numbat")
		e.object(t, "good", "quokka")
		e.queue(t, "bad", "good")
		r := e.repairer()
		r.Objects = failingObjects{ObjectStore: drv.Objects(), bad: "bad"}
		e.runDue(t, r)
		if len(e.rows(t, "good")) != 1 {
			t.Fatal("the object after the failing one was not embedded")
		}
		_, req := e.only(t)
		if !slices.Equal(req.Objects, []string{"bad"}) || req.Tries["bad"] != 1 {
			t.Fatalf("left %v tries %v", req.Objects, req.Tries)
		}
	})
}

// A repair job that fails for good says which model and how many objects
// leave the queue; a failure the pool retries does not.
func TestRepair_FailedJobWarns(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		var logs strings.Builder
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })
		e := newStubEnv(t, drv)
		e.object(t, "a", "numbat")
		r := e.repairer()
		handle := func(model string, retries int) string {
			t.Helper()
			logs.Reset()
			payload, err := migrate.Request{ModelID: model, Objects: []string{"a", "b"}}.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Handle(context.Background(), &storage.Job{ID: "j", Payload: payload, RetryCount: retries, MaxRetries: 3}); err == nil {
				t.Fatal("job did not fail")
			}
			return logs.String()
		}
		warned := func(out, model string) bool {
			return strings.Contains(out, "level=WARN") && strings.Contains(out, "job failed") &&
				strings.Contains(out, "model_id="+model) && strings.Contains(out, "objects=2")
		}
		if out := handle("missing@1", 0); !warned(out, "missing@1") {
			t.Errorf("permanent failure: no warning:\n%s", out)
		}
		r.Store = failingIndex{drv.Embeddings()}
		if out := handle(stubID, 0); strings.Contains(out, "job failed") {
			t.Errorf("warned about a failure that is retried:\n%s", out)
		}
		if out := handle(stubID, 3); !warned(out, stubID) {
			t.Errorf("last retry: no warning:\n%s", out)
		}
	})
}

type failingIndex struct{ storage.EmbeddingStore }

func (failingIndex) EnsureIndex(context.Context, storage.EmbeddingModelSpec) error {
	return errors.New("disk on fire")
}
