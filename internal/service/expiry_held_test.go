package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// pageListCounter counts the listings of entity pages.
type pageListCounter struct {
	storage.StorageDriver
	lists *int
}

func (d pageListCounter) Objects() storage.ObjectStore {
	return countingList{ObjectStore: d.StorageDriver.Objects(), lists: d.lists}
}

type countingList struct {
	storage.ObjectStore
	lists *int
}

func (l countingList) List(ctx context.Context, f storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	if f.Type == EntityPageType {
		*l.lists++
	}
	return l.ObjectStore.List(ctx, f)
}

// A held object costs a sweep no listing of the entity pages: held rows
// stay, so every sweep meets them again.
func TestSweepExpired_HeldObjectListsNoEntityPages(t *testing.T) {
	_, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)
	stays(t, drv, "held", "held", now.Add(-time.Hour))
	lists := 0
	svc := New(pageListCounter{StorageDriver: drv, lists: &lists}, nil, nil, nil, "", nil)

	res, err := svc.SweepExpired(ownerCtx(), now, 10)
	require.NoError(t, err)
	assert.Equal(t, 1, res.SkippedHeld)
	assert.Zero(t, lists)
}

// A redaction that leaves the content alone leaves its preview flagged.
func TestSweepExpired_MetadataScopeKeepsTextTruncated(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	svc.Cfg.Storage.Blob.Threshold = 32
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	storeExternalized(t, svc, "doc", expiryBody)
	before, err := drv.Objects().Get(ctx, "doc")
	require.NoError(t, err)
	require.Equal(t, true, before.Metadata["text_content_truncated"])
	expire(t, drv, "doc", "metadata", now)

	svc.AllowPartialExpiry()
	res, err := svc.SweepExpired(ctx, now, 10)
	require.NoError(t, err)
	require.Equal(t, []string{"doc"}, res.RedactedIDs)
	got, err := drv.Objects().Get(ctx, "doc")
	require.NoError(t, err)
	assert.Equal(t, true, got.Metadata["text_content_truncated"])
	read, err := svc.GetObject(ctx, "doc")
	require.NoError(t, err)
	assert.Equal(t, expiryBody, read.TextContent)
}
