package service

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// sealBetweenChecks seals an object between the completion's sealed
// check and the amendment write: once the job's amendment is read, the
// second object read (the write's reload) finds the object encrypted.
type sealBetweenChecks struct {
	storage.StorageDriver
	mu    sync.Mutex
	armed bool
	gets  int
}

type sealBetweenJobs struct {
	storage.JobStore
	d *sealBetweenChecks
}

func (j sealBetweenJobs) Amendment(ctx context.Context, id string) (storage.JobAmendment, int64, error) {
	j.d.mu.Lock()
	j.d.armed = true
	j.d.mu.Unlock()
	return j.JobStore.Amendment(ctx, id)
}

type sealBetweenObjects struct {
	storage.ObjectStore
	d *sealBetweenChecks
}

func (o sealBetweenObjects) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	o.d.mu.Lock()
	seal := false
	if o.d.armed {
		o.d.gets++
		seal = o.d.gets == 2
	}
	o.d.mu.Unlock()
	if seal {
		obj, err := o.ObjectStore.Get(ctx, id)
		if err == nil {
			obj.Encrypted = true
			err = o.Update(ctx, obj)
		}
		if err != nil {
			return nil, err
		}
	}
	return o.ObjectStore.Get(ctx, id)
}

func (d *sealBetweenChecks) Jobs() storage.JobStore {
	return sealBetweenJobs{JobStore: d.StorageDriver.Jobs(), d: d}
}
func (d *sealBetweenChecks) Objects() storage.ObjectStore {
	return sealBetweenObjects{ObjectStore: d.StorageDriver.Objects(), d: d}
}

// RunAmendmentSealedBeforeWrite: a result sealed after the completion
// checked it, before the amendment is written, gets no amendment: the
// write checks again on the object it writes. The note stays as the
// request left it and the drop is counted.
func RunAmendmentSealedBeforeWrite(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, pool := rsWorkerEnv(t, &sealBetweenChecks{StorageDriver: newDriver(t)})
	first := e.submit(ownerCtx(), rsBody)
	e.submit(ownerCtx(), rsWith(rsBody, func(r *AnalyzeRequest) { r.Note = "late secret" }))
	done := drain(first.JobID)
	obj := e.object(done.ResultID)
	require.True(t, obj.Encrypted, "fixture: the result was sealed before the write")
	assert.Equal(t, "first", obj.InboxNote, "the amendment was written onto a sealed object")
	assert.Equal(t, int64(1), pool.RunCounters().AmendmentsDropped)
}

func TestAmendmentSealedBeforeWrite(t *testing.T) {
	RunAmendmentSealedBeforeWrite(t, sqliteDriver)
}
