package migrate_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Objects another instance wrote here get their vectors from one job that is
// due at once.
func TestQueueArrived_EmbedsAtOnce(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "a", "numbat")
		e.object(t, "b", "quokka")
		migrate.QueueArrived(context.Background(), drv, arrived("a", "b"))

		job, req := e.only(t)
		if !slices.Equal(req.Objects, []string{"a", "b"}) {
			t.Fatalf("objects %v", req.Objects)
		}
		if job.RunAfter != nil && job.RunAfter.After(time.Now()) {
			t.Errorf("waits until %s", job.RunAfter)
		}
		e.runDue(t, e.repairer())
		if len(e.rows(t, "a")) == 0 || len(e.rows(t, "b")) == 0 {
			t.Error("an object was left without a vector")
		}
	})
}

func arrived(ids ...string) []storage.KnowledgeObject {
	var out []storage.KnowledgeObject
	for _, id := range ids {
		out = append(out, storage.KnowledgeObject{ID: id, Type: "text", Status: storage.ObjectStatusActive})
	}
	return out
}

// Nothing is queued for nothing, nor for what is not embedded where it is made.
func TestQueueArrived_LeavesOutWhatIsNeverEmbedded(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		migrate.QueueArrived(context.Background(), drv, nil)
		migrate.QueueArrived(context.Background(), drv, []storage.KnowledgeObject{
			{ID: "raw", Type: "text", Status: storage.ObjectStatusRaw}, {ID: "page", Type: "entity_page", Status: storage.ObjectStatusActive},
			{ID: "sealed", Type: "text", Status: storage.ObjectStatusActive, Encrypted: true},
		})
		if list, _ := e.jobs(t, storage.JobPending); len(list) != 0 {
			t.Errorf("%d jobs", len(list))
		}
	})
}

// A job waiting out failed runs does not hold new objects back.
func TestQueueArrived_DoesNotWaitForFailedOnes(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "old", "numbat")
		e.queue(t, "old")
		e.stub.Answer(embeddingtest.AnswerError)
		e.runDue(t, e.repairer())
		_, waiting := e.only(t)
		if waiting.Attempt != 1 {
			t.Fatalf("attempt %d", waiting.Attempt)
		}

		e.object(t, "new", "quokka")
		migrate.QueueArrived(context.Background(), drv, arrived("new"))
		_, reqs := e.jobs(t, storage.JobPending)
		if len(reqs) != 2 {
			t.Fatalf("%d jobs, want the waiting one and a new one", len(reqs))
		}
		for _, r := range reqs {
			if slices.Contains(r.Objects, "new") && r.Attempt != 0 {
				t.Errorf("joined a job at attempt %d", r.Attempt)
			}
		}
	})
}
