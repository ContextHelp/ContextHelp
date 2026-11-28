package jobs

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

type panicStep struct{ pipeline.BaseContract }

func (panicStep) Name() string { return "panic-step" }
func (panicStep) Run(context.Context, *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	panic("step blew up")
}

// A panicking task handler fails its job without a retry, leaves the
// worker running, and a restart does not run the job again.
func TestTask_PanicFailsJobAndKeepsWorkerAlive(t *testing.T) {
	pool, q, _ := taskPool(t)
	var panics, ok atomic.Int32
	pool.Handle(testTaskType, func(context.Context, *storage.Job) (string, error) {
		panics.Add(1)
		panic("handler blew up")
	})
	pool.Handle("test:ok", func(context.Context, *storage.Job) (string, error) {
		ok.Add(1)
		return "fine", nil
	})
	bad := enqueueTask(t, q, "x")
	stop := startPool(pool)

	got := waitStatus(t, q, bad.ID, storage.JobFailed)
	if got.RetryCount != 0 || panics.Load() != 1 {
		t.Errorf("retries %d, runs %d; a panic must fail the job without a retry", got.RetryCount, panics.Load())
	}
	if !strings.Contains(got.Error, "panicked") || !strings.Contains(got.Error, testTaskType) || strings.Contains(got.Error, "handler blew up") {
		t.Errorf("job error %q must name the handler and not carry the panic value", got.Error)
	}

	// The single worker survived: it still takes the next job.
	good, err := q.EnqueueTask(context.Background(), "test:ok", "y", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q, good.ID, storage.JobCompleted)
	stop()

	// A second start leaves the failed job alone.
	stop = startPool(pool)
	defer stop()
	later, err := q.EnqueueTask(context.Background(), "test:ok", "z", 0)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, q, later.ID, storage.JobCompleted)
	if panics.Load() != 1 {
		t.Errorf("failed job re-ran after restart: %d runs", panics.Load())
	}
}

// A step that panics fails its ingest job and the worker goes on.
func TestProcess_StepPanicFailsJobAndKeepsWorkerAlive(t *testing.T) {
	e := newSubmissionEnv(t, panicStep{})
	bad := makeJob("job-panic-1")
	bad.Pipeline = "test.seen"
	if err := e.q.Enqueue(context.Background(), bad); err != nil {
		t.Fatal(err)
	}
	stop := startPool(e.pool)
	defer stop()

	got := waitStatus(t, e.q, bad.ID, storage.JobFailed)
	if got.RetryCount != 0 || strings.Contains(got.Error, "step blew up") || !strings.Contains(got.Error, "panicked") {
		t.Errorf("job: retries %d, error %q", got.RetryCount, got.Error)
	}

	good := makeJob("job-panic-2")
	good.Payload = "a plain note about the worker surviving a panic"
	if err := e.q.Enqueue(context.Background(), good); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, e.q, good.ID, storage.JobCompleted)
}

// panicOnBus is a recording bus whose publish of one topic panics, as a
// misbehaving subscriber would.
type panicOnBus struct {
	recordingBus
	topic string
}

func (b *panicOnBus) Publish(ctx context.Context, e kitbus.Event) error {
	if string(e.Topic) == b.topic {
		panic("subscriber blew up")
	}
	return b.recordingBus.Publish(ctx, e)
}

// A panic after the job is settled (fan-out, event subscriber) only logs:
// the job stays completed with its result and no job.failed is emitted.
func TestProcess_PanicAfterSettlementKeepsJobCompleted(t *testing.T) {
	cases := map[string]func(p *WorkerPool, b *panicOnBus){
		"fan-out": func(p *WorkerPool, _ *panicOnBus) {
			p.SetFanOut(func(context.Context, string) error { panic("fan-out blew up") })
		},
		"subscriber": func(_ *WorkerPool, b *panicOnBus) { b.topic = string(TopicJobCompleted) },
	}
	for name, arm := range cases {
		t.Run(name, func(t *testing.T) {
			driver := storageutil.NewTestDriver(t)
			q := NewQueue(driver.Jobs())
			bus := &panicOnBus{}
			pool := NewWorkerPool(q, builtins.Registry(), driver, 1, bus, defaultTestJobsCfg())
			arm(pool, bus)
			first := makeJob("job-post-1")
			first.Payload = "a note about quokkas that settles before the panic"
			if err := q.Enqueue(context.Background(), first); err != nil {
				t.Fatal(err)
			}
			stop := startPool(pool)
			defer stop()

			got := waitStatus(t, q, first.ID, storage.JobCompleted)
			if got.ResultID == "" {
				t.Error("completed job lost its result")
			}
			second := makeJob("job-post-2")
			second.Payload = "another note about numbats, run by the surviving worker"
			if err := q.Enqueue(context.Background(), second); err != nil {
				t.Fatal(err)
			}
			waitStatus(t, q, second.ID, storage.JobCompleted)
			if got, _ := q.Get(context.Background(), first.ID); got.Status != storage.JobCompleted {
				t.Errorf("first job is %s after the second ran", got.Status)
			}
			if bus.has(string(TopicJobFailed)) {
				t.Error("job.failed emitted for a completed job")
			}
		})
	}
}
