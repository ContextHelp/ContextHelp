package migrate_test

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// failedDraft is what the embedding step leaves when the models' calls fail.
func failedDraft(models ...string) *storage.KnowledgeObject {
	return &storage.KnowledgeObject{Unembedded: models}
}

func (e *stubEnv) queue(t *testing.T, ids ...string) {
	t.Helper()
	for _, id := range ids {
		migrate.QueueRepair(context.Background(), e.drv.Jobs(), id, failedDraft(stubID), nil)
	}
}

// jobs returns the jobs in status with their requests.
func (e *stubEnv) jobs(t *testing.T, status storage.JobStatus) ([]*storage.Job, []migrate.Request) {
	t.Helper()
	list, _, err := e.drv.Jobs().List(context.Background(), storage.JobFilter{Type: migrate.JobType, Status: status})
	if err != nil {
		t.Fatal(err)
	}
	var reqs []migrate.Request
	for _, j := range list {
		req, err := migrate.Decode(j.Payload)
		if err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, req)
	}
	return list, reqs
}

// only returns the single pending repair job.
func (e *stubEnv) only(t *testing.T) (*storage.Job, migrate.Request) {
	t.Helper()
	list, reqs := e.jobs(t, storage.JobPending)
	if len(list) != 1 {
		t.Fatalf("%d pending jobs, want 1", len(list))
	}
	return list[0], reqs[0]
}

// runDue claims the pending repair job once its delay has passed and runs
// it as the worker pool does.
func (e *stubEnv) runDue(t *testing.T, r *migrate.Runner) {
	t.Helper()
	ctx := context.Background()
	job, err := e.drv.Jobs().AcquireNextAt(ctx, time.Now().Add(7*time.Hour))
	if err != nil || job == nil {
		t.Fatalf("no job to run: %v", err)
	}
	res, err := r.Handle(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.drv.Jobs().Complete(ctx, job.ID, res); err != nil {
		t.Fatal(err)
	}
}

func (e *stubEnv) repairer() *migrate.Runner {
	r := e.runner()
	r.Jobs = e.drv.Jobs()
	return r
}

func requireDelay(t *testing.T, job *storage.Job, want time.Duration) {
	t.Helper()
	if job.RunAfter == nil {
		t.Fatalf("job is not delayed, want %s", want)
	}
	if got := time.Until(*job.RunAfter); got < want-5*time.Second || got > want+time.Second {
		t.Fatalf("job runs in %s, want %s", got.Round(time.Second), want)
	}
}

func requireWaiting(t *testing.T, drv storage.StorageDriver, want int) {
	t.Helper()
	got, err := migrate.Waiting(context.Background(), drv.Jobs())
	if err != nil {
		t.Fatal(err)
	}
	if got[stubID] != want {
		t.Fatalf("waiting = %v, want %d for %s", got, want, stubID)
	}
}

// Failures of one model share one delayed job; only the queued objects are
// embedded, by the run itself.
func TestRepair_OneDelayedJobForTheFailedObjectsOnly(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		registerModel(t, drv, e.reg, e.stub.Model("other@1", false))
		e.object(t, "obj-1", "numbat")
		e.object(t, "obj-2", "quokka")
		e.object(t, "raw-capture", "never embedded")

		e.queue(t, "obj-1", "obj-2", "obj-1", "obj-gone")
		job, req := e.only(t)
		requireDelay(t, job, time.Minute)
		if !slices.Equal(req.Objects, []string{"obj-1", "obj-2", "obj-gone"}) {
			t.Fatalf("objects = %v", req.Objects)
		}
		requireWaiting(t, drv, 3)
		if got, err := drv.Jobs().AcquireNext(context.Background()); err == nil && got != nil {
			t.Fatal("the repair job is claimable before its delay")
		}
		migrate.QueueRepair(context.Background(), drv.Jobs(), "obj-1", failedDraft("other@1"), nil)
		if list, _ := e.jobs(t, storage.JobPending); len(list) != 2 {
			t.Fatalf("%d pending jobs for two models, want 2", len(list))
		}

		// Run the first model's job (claimed oldest first).
		e.runDue(t, e.repairer())
		for _, id := range []string{"obj-1", "obj-2"} {
			if len(e.rows(t, id)) != 1 {
				t.Errorf("%s: not embedded", id)
			}
		}
		if len(e.rows(t, "raw-capture")) != 0 {
			t.Error("an object nothing queued was embedded")
		}
		requireWaiting(t, drv, 0)
	})
}

// A storage failure queues the models of the vectors it lost.
func TestRepair_StoreFailureIsQueued(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		draft := &storage.KnowledgeObject{Vectors: []storage.ObjectVector{{ModelID: stubID}}}
		migrate.QueueRepair(context.Background(), drv.Jobs(), "obj-1", draft, nil)
		if list, _ := e.jobs(t, storage.JobPending); len(list) != 0 {
			t.Fatalf("nothing failed, yet %d jobs", len(list))
		}
		migrate.QueueRepair(context.Background(), drv.Jobs(), "obj-1", draft, context.DeadlineExceeded)
		e.only(t)
	})
}

// An encrypted capture is not queued: a repair would embed its sealed text.
func TestRepair_EncryptedCaptureIsNotQueued(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		draft := failedDraft(stubID)
		draft.Encrypted = true
		migrate.QueueRepair(context.Background(), drv.Jobs(), "obj-1", draft, nil)
		if list, _ := e.jobs(t, storage.JobPending); len(list) != 0 {
			t.Fatalf("%d jobs for an encrypted capture", len(list))
		}
	})
}

// An object that got its vector meanwhile costs no model call.
func TestRepair_ObjectEmbeddedMeanwhileIsLeft(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat")
		if _, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID}); err != nil {
			t.Fatal(err)
		}
		e.queue(t, "obj-1")
		calls := len(e.stub.Inputs())
		e.runDue(t, e.repairer())
		if got := len(e.stub.Inputs()); got != calls {
			t.Fatalf("%d calls for an object that has its vector", got-calls)
		}
		requireWaiting(t, drv, 0)
	})
}

// While the provider answers nothing usable, a run stops after three
// failures, the delays grow to a cap, and each object is given up, with a
// warning, after eight tries of its own.
func TestRepair_BacksOffAndGivesUp(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		var logs strings.Builder
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })

		e := newStubEnv(t, drv)
		var ids []string
		for i := range 5 {
			id := fmt.Sprintf("obj-%d", i)
			e.object(t, id, "text "+id)
			ids = append(ids, id)
		}
		e.queue(t, ids...)
		e.stub.Answer(embeddingtest.AnswerError)

		delays := []time.Duration{4 * time.Minute, 16 * time.Minute, 64 * time.Minute, 256 * time.Minute, 6 * time.Hour, 6 * time.Hour, 6 * time.Hour}
		for run, want := range delays {
			before := len(e.stub.Inputs())
			e.runDue(t, e.repairer())
			if got := len(e.stub.Inputs()) - before; got != 3 {
				t.Fatalf("run %d: %d calls, want 3", run+1, got)
			}
			job, req := e.only(t)
			requireDelay(t, job, want)
			if len(req.Objects) != len(ids) {
				t.Fatalf("run %d: %d objects queued, want %d", run+1, len(req.Objects), len(ids))
			}
		}
		if strings.Contains(logs.String(), "gave up") {
			t.Fatal("gave up early")
		}
		for runs := 0; ; runs++ {
			if list, _ := e.jobs(t, storage.JobPending); len(list) == 0 {
				break
			}
			if runs > 2*len(ids) {
				t.Fatal("never gives up")
			}
			e.runDue(t, e.repairer())
		}
		tries := map[string]int{}
		for _, in := range e.stub.Inputs() {
			tries[in]++
		}
		for in, n := range tries {
			if n != 8 {
				t.Errorf("%q given up after %d tries, want 8", in, n)
			}
		}
		if len(tries) != len(ids) || !strings.Contains(logs.String(), "gave up") {
			t.Fatalf("tried %v, log:\n%s", tries, logs.String())
		}
	})
}

// An object is not given up for runs that never reached it.
func TestRepair_UntriedObjectIsNotGivenUp(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		const bad = 24 // eight runs of three failures
		for i := range bad {
			id := fmt.Sprintf("bad-%d", i)
			e.object(t, id, "poison "+id)
			e.queue(t, id)
		}
		e.object(t, "good", "quokka")
		e.queue(t, "good")
		e.stub.AnswerBy(func(in string) string {
			if strings.Contains(in, "poison") {
				return embeddingtest.AnswerZero
			}
			return embeddingtest.AnswerVector
		})
		for range bad/3 + 1 {
			e.runDue(t, e.repairer())
		}
		if len(e.rows(t, "good")) != 1 {
			t.Fatal("good object not embedded")
		}
	})
}

// With two pending jobs of one model, failures join the one that waits
// longer.
func TestRepair_JoinsTheLatestAttempt(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		for attempt := range 2 {
			payload, err := migrate.Request{ModelID: stubID, Objects: []string{fmt.Sprintf("a%d", attempt)}, Attempt: attempt}.Encode()
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if err := drv.Jobs().Create(context.Background(), &storage.Job{
				ID: fmt.Sprintf("job-%d", attempt), Type: migrate.JobType, Status: storage.JobPending,
				Payload: payload, CreatedAt: now, UpdatedAt: now,
			}); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 10 {
			e.queue(t, fmt.Sprintf("new-%d", i))
		}
		_, reqs := e.jobs(t, storage.JobPending)
		for _, req := range reqs {
			if want := 1 + 10*req.Attempt; len(req.Objects) != want {
				t.Fatalf("attempt %d holds %d objects, want %d", req.Attempt, len(req.Objects), want)
			}
		}
	})
}

// Objects that always fail do not starve the others, and a run that
// embeds something starts the delays again.
func TestRepair_PoisonedObjectsDoNotStarveTheRest(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		for _, id := range []string{"bad-1", "bad-2", "bad-3"} {
			e.object(t, id, "poison "+id)
			e.queue(t, id)
		}
		e.object(t, "good", "quokka")
		e.queue(t, "good")
		e.stub.AnswerBy(func(in string) string {
			if strings.Contains(in, "poison") {
				return embeddingtest.AnswerZero
			}
			return embeddingtest.AnswerVector
		})

		e.runDue(t, e.repairer())
		_, req := e.only(t)
		if req.Objects[0] != "good" {
			t.Fatalf("untried object not first: %v", req.Objects)
		}
		e.runDue(t, e.repairer())
		if len(e.rows(t, "good")) != 1 {
			t.Fatal("good object not embedded")
		}
		job, req := e.only(t)
		requireDelay(t, job, time.Minute)
		if len(req.Objects) != 3 {
			t.Fatalf("objects = %v", req.Objects)
		}
	})
}

// Objects added to a pending job keep the job's schedule and their own
// full number of tries.
func TestRepair_LaterObjectsKeepTheirTries(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "old", "numbat")
		e.queue(t, "old")
		e.stub.Answer(embeddingtest.AnswerError)
		for range 7 {
			e.runDue(t, e.repairer())
		}
		e.object(t, "new", "quokka")
		e.queue(t, "new")
		e.runDue(t, e.repairer())
		_, req := e.only(t)
		if !slices.Equal(req.Objects, []string{"new"}) || req.Tries["new"] != 1 {
			t.Fatalf("objects %v tries %v, want only new with 1 try", req.Objects, req.Tries)
		}
	})
}

// A repair on a sharing instance writes the masked variant, also for an
// object whose raw vector is stored.
func TestRepair_MaskedVariant(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		now := time.Now()
		obj := &storage.KnowledgeObject{ID: "card", Type: "note", RawContent: "card", CreatedAt: now, UpdatedAt: now,
			Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{
				{ID: "card/section/0", NodeType: storage.NodeTypeSection, Content: "Sarah leads ops"},
				{ID: "card/section/1", NodeType: storage.NodeTypeSection, Content: "kids Leo and Mia"},
			}}}
		storage.SetNodeClasses(&obj.Graph.Nodes[1], []string{"personal"})
		if err := drv.Objects().Create(context.Background(), obj); err != nil {
			t.Fatal(err)
		}
		e.stub.AnswerBy(func(in string) string {
			if strings.TrimSpace(in) == "Sarah leads ops" {
				return embeddingtest.AnswerZero
			}
			return embeddingtest.AnswerVector
		})
		r := e.repairer()
		r.Masked = true
		e.queue(t, "card")
		e.runDue(t, r)
		if n := len(e.rows(t, "card")); n != 1 {
			t.Fatalf("%d rows, want the raw one", n)
		}
		requireWaiting(t, drv, 1)

		e.stub.Answer(embeddingtest.AnswerVector)
		e.runDue(t, r)
		if n := len(e.rows(t, "card")); n != 2 {
			t.Fatalf("%d rows, want raw and masked", n)
		}
		requireWaiting(t, drv, 0)
	})
}
