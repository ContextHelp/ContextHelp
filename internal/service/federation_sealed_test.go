package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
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
