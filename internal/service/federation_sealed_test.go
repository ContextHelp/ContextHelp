package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A pushed encrypted object's content hash is keyed under the pushing
// instance's hash key, meaningless here: it is matched by id only and
// stored with no content hash. An object here holding the same hash
// does not stop it; a second push of it is a no-op.
func TestFederationAccept_EncryptedObjectMatchedByIDOnly(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	now := time.Now().UTC()
	n, err := svc.FederationAccept(ctx, []storage.KnowledgeObject{{
		ID: "open-1", Type: "text", RawContent: "open", Source: "peer://x", ContentHash: "same-hash", CreatedAt: now, UpdatedAt: now,
	}}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	sealed := storage.KnowledgeObject{
		ID: "sealed-1", Type: "text", RawContent: "ctxt:enc:v1:c2VhbGVk", Source: "peer://x", ContentHash: "same-hash",
		Encrypted: true, CreatedAt: now, UpdatedAt: now,
	}
	n, err = svc.FederationAccept(ctx, []storage.KnowledgeObject{sealed}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the encrypted object was deduped by its content hash")
	got, err := svc.store.Objects().Get(ctx, "sealed-1")
	require.NoError(t, err)
	require.Empty(t, got.ContentHash, "the pushed encrypted object stored the pusher's content hash")

	n, err = svc.FederationAccept(ctx, []storage.KnowledgeObject{sealed}, nil, nil)
	require.NoError(t, err, "a second push of the encrypted object")
	require.Zero(t, n)
}

// An encrypted object pushed again under an id this store already holds
// encrypted with a content hash (a plain hash, pushed before hashes of
// sealed content were keyed) drops that hash; the push creates nothing.
// A plaintext row under the id is left alone.
func TestFederationAccept_EncryptedRePushDropsTheStoredHash(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	now := time.Now().UTC()
	held := &storage.KnowledgeObject{
		ID: "sealed-1", Type: "text", RawContent: "ctxt:enc:v1:c2VhbGVk", Source: "peer://x", ContentHash: "plain-hash",
		Encrypted: true, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, svc.store.Objects().Create(ctx, held))
	open := &storage.KnowledgeObject{
		ID: "open-1", Type: "text", RawContent: "open", Source: "peer://x", ContentHash: "open-hash", CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, svc.store.Objects().Create(ctx, open))

	again := *held
	again.ContentHash = ""
	openAsSealed := *open
	openAsSealed.Encrypted = true
	n, err := svc.FederationAccept(ctx, []storage.KnowledgeObject{again, openAsSealed}, nil, nil)
	require.NoError(t, err)
	require.Zero(t, n)
	got, err := svc.store.Objects().Get(ctx, "sealed-1")
	require.NoError(t, err)
	require.Empty(t, got.ContentHash, "the stored plain hash of the encrypted object was kept")
	require.True(t, got.Encrypted)
	kept, err := svc.store.Objects().Get(ctx, "open-1")
	require.NoError(t, err)
	require.Equal(t, "open-hash", kept.ContentHash, "a plaintext row was touched")
}

// changedOnUpdate is a store where every conditional write of object id
// finds the row changed since it was read, as a concurrent write does.
type changedOnUpdate struct {
	storage.StorageDriver
	id string
}

func (d changedOnUpdate) Objects() storage.ObjectStore {
	return changedObjects{d.StorageDriver.Objects(), d.id}
}

type changedObjects struct {
	storage.ObjectStore
	id string
}

func (o changedObjects) UpdateUnchanged(ctx context.Context, obj *storage.KnowledgeObject, seq int64) error {
	if obj.ID == o.id {
		return storage.ErrObjectChanged
	}
	return o.ObjectStore.UpdateUnchanged(ctx, obj, seq)
}

// A re-pushed encrypted object whose stored hash cannot be dropped (the
// row changed under the write) does not stop the batch: the objects
// after it are still stored, and the failure is reported, naming the
// object, once the batch is done.
func TestFederationAccept_DropFailureKeepsTheBatchGoing(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	svc := serviceOn(t, changedOnUpdate{drv, "sealed-1"})
	ctx := ownerCtx()
	now := time.Now().UTC()
	held := &storage.KnowledgeObject{
		ID: "sealed-1", Type: "text", RawContent: "ctxt:enc:v1:c2VhbGVk", Source: "peer://x", ContentHash: "plain-hash",
		Encrypted: true, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, drv.Objects().Create(ctx, held))

	again := *held
	again.ContentHash = ""
	next := storage.KnowledgeObject{
		ID: "after-1", Type: "text", RawContent: "after", Source: "peer://x", ContentHash: "after-hash", CreatedAt: now, UpdatedAt: now,
	}
	n, err := svc.FederationAccept(ctx, []storage.KnowledgeObject{again, next}, nil, nil)
	require.ErrorIs(t, err, storage.ErrObjectChanged)
	require.Contains(t, err.Error(), "sealed-1")
	require.Equal(t, 1, n, "the object after the failed drop was not stored")
	_, err = drv.Objects().Get(ctx, "after-1")
	require.NoError(t, err)
}

// failingGet is a store where looking up object id fails while fail is
// set, as a transient read error does.
type failingGet struct {
	storage.StorageDriver
	id   string
	fail *bool
}

func (d failingGet) Objects() storage.ObjectStore {
	return failingGetObjects{d.StorageDriver.Objects(), d.id, d.fail}
}

type failingGetObjects struct {
	storage.ObjectStore
	id   string
	fail *bool
}

func (o failingGetObjects) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	if id == o.id && *o.fail {
		return nil, errors.New("database is locked")
	}
	return o.ObjectStore.Get(ctx, id)
}

// RunFederationAcceptResendAfterAFailedLookupSettles: a batch whose
// encrypted object could not be looked up stores the rest and fails, so
// the pusher sends it again; the resend stores the encrypted object and
// settles: the edge to it from an object the first accept stored is held
// once, its endpoints both stored, and the resend does not fail on it.
func RunFederationAcceptResendAfterAFailedLookupSettles(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	fail := true
	svc := serviceOn(t, failingGet{drv, "sealed-1", &fail})
	ctx := ownerCtx()
	now := time.Now().UTC()
	sealed := storage.KnowledgeObject{
		ID: "sealed-1", Type: "text", RawContent: "ctxt:enc:v1:c2VhbGVk", Source: "peer://x",
		Encrypted: true, CreatedAt: now, UpdatedAt: now,
	}
	before := storage.KnowledgeObject{
		ID: "before-1", Type: "text", RawContent: "before", Source: "peer://x", ContentHash: "before-hash", CreatedAt: now, UpdatedAt: now,
	}
	edge := storage.Edge{ID: "edge-1", FromType: storage.EdgeEndpointObject, FromID: "before-1",
		ToType: storage.EdgeEndpointObject, ToID: "sealed-1", EdgeType: "related", Weight: 1, CreatedAt: now}
	batch := func() ([]storage.KnowledgeObject, []storage.Edge) {
		return []storage.KnowledgeObject{before, sealed}, []storage.Edge{edge}
	}

	objs, edges := batch()
	_, err := svc.FederationAccept(ctx, objs, edges, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "sealed-1")

	fail = false
	objs, edges = batch()
	n, err := svc.FederationAccept(ctx, objs, edges, nil)
	require.NoError(t, err, "the resend failed")
	require.Equal(t, 1, n, "the resend did not store the encrypted object")
	_, err = drv.Objects().Get(ctx, "sealed-1")
	require.NoError(t, err)
	held, err := drv.Edges().ListFrom(ctx, storage.EdgeEndpointObject, "before-1")
	require.NoError(t, err)
	require.Len(t, held, 1)
	require.Equal(t, "sealed-1", held[0].ToID)
}

func TestFederationAccept_ResendAfterAFailedLookupSettles(t *testing.T) {
	RunFederationAcceptResendAfterAFailedLookupSettles(t, sqliteDriver)
}
