package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// An expiry redaction of externalized content leaves no unredacted copy:
// the row lets go of the blob, which is deleted once no other row holds
// it.
func TestSweepExpired_ExternalizedContentKeepsNoUnredactedBlob(t *testing.T) {
	const email = "bob@example.com"
	body := "Call " + email + " about the architecture review, then file the notes."
	for name, tc := range map[string]struct {
		scope, content, want string
	}{
		"pattern":        {"emails", body, strings.ReplaceAll(body, email, expiredRedactionPlaceholder)},
		"raw content":    {"raw content, keep summary", body, ""},
		"and metadata":   {"emails and metadata", body, strings.ReplaceAll(body, email, expiredRedactionPlaceholder)},
		"short leftover": {"emails", "to " + email + " and " + email, "to " + expiredRedactionPlaceholder + " and " + expiredRedactionPlaceholder},
	} {
		t.Run(name, func(t *testing.T) {
			svc, drv, _ := newEraseTestService(t)
			svc.Cfg.Storage.Blob.Threshold = 32
			ctx := ownerCtx()
			now := time.Now().UTC().Truncate(time.Second)
			old := storeExternalized(t, svc, "doc", tc.content)
			expire(t, drv, "doc", tc.scope, now)

			svc.AllowPartialExpiry()
			res, err := svc.SweepExpired(ctx, now, 100)
			require.NoError(t, err)
			require.Equal(t, []string{"doc"}, res.RedactedIDs)

			got, err := svc.GetObject(ctx, "doc")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.RawContent)
			assert.NotContains(t, got.TextContent, email)
			n, err := drv.Objects().CountBlobRefs(ctx, old)
			require.NoError(t, err)
			assert.Zero(t, n, "the row still refers to the unredacted blob")
			have, err := drv.Blobs().Exists(ctx, old)
			require.NoError(t, err)
			assert.False(t, have, "the unredacted blob is still stored")
		})
	}
}

// The blob stays while another row holds the same content, and content
// the scope leaves as it was keeps its blob.
func TestSweepExpired_ExternalizedContentOtherHoldersKeepIt(t *testing.T) {
	svc, drv, _ := newEraseTestService(t)
	svc.Cfg.Storage.Blob.Threshold = 32
	ctx := ownerCtx()
	now := time.Now().UTC().Truncate(time.Second)
	shared := "Mail carol@example.com the quarterly figures before Friday."
	plain := "Nothing in this long note matches the scope at all, not once."
	key := storeExternalized(t, svc, "shared-a", shared)
	require.Equal(t, key, storeExternalized(t, svc, "shared-b", shared))
	plainKey := storeExternalized(t, svc, "plain", plain)
	expire(t, drv, "shared-a", "emails", now)
	expire(t, drv, "plain", "emails", now)

	svc.AllowPartialExpiry()
	res, err := svc.SweepExpired(ctx, now, 100)
	require.NoError(t, err)
	require.Len(t, res.RedactedIDs, 2)

	for id, want := range map[string]string{"shared-b": shared, "plain": plain} {
		got, err := svc.GetObject(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, want, got.RawContent, id)
	}
	for _, k := range []string{key, plainKey} {
		n, err := drv.Objects().CountBlobRefs(ctx, k)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
	}
}

// storeExternalized creates object id with content above the blob
// threshold and returns its blob key.
func storeExternalized(t *testing.T, svc *Service, id, content string) string {
	t.Helper()
	ctx := ownerCtx()
	now := time.Now().UTC()
	require.NoError(t, svc.Store(ctx).Objects().Create(ctx, &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: "seed", CreatedAt: now, UpdatedAt: now,
	}))
	obj, err := svc.GetObject(ctx, id)
	require.NoError(t, err)
	obj.RawContent, obj.TextContent = content, ""
	require.NoError(t, svc.UpdateObject(ctx, obj))
	row, err := svc.Store(ctx).Objects().Get(ctx, id)
	require.NoError(t, err)
	key, ok := row.ContentRef(row.RawContent)
	require.True(t, ok, "content was not externalized: %q", row.RawContent)
	return key
}

func expire(t *testing.T, drv storage.StorageDriver, id, scope string, now time.Time) {
	t.Helper()
	ctx := ownerCtx()
	obj, err := drv.Objects().Get(ctx, id)
	require.NoError(t, err)
	past := now.Add(-time.Minute)
	obj.ExpiresAt, obj.ExpiryScope = &past, scope
	require.NoError(t, drv.Objects().Update(ctx, obj))
}
