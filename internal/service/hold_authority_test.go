package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	authHoldObject = "o-authority-held"
	authHoldKey    = "bos://core.documents/doc_authority"
	authHoldID     = "lit-authority"
)

// seedAuthorityHold stores one object and has the access authority
// place a hold on it.
func seedAuthorityHold(t *testing.T, svc *Service, drv storage.StorageDriver) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: authHoldObject, Type: "document", Status: storage.ObjectStatusActive,
		RawContent: "kept for counsel", TextContent: "kept for counsel",
		Source: AuthoritySource, SourceKey: authHoldKey, CreatedAt: now, UpdatedAt: now,
	}))
	_, err := svc.PlaceHold(WithAuthority(ownerCtx()), PlaceHoldOptions{
		ObjectID: authHoldObject, HoldID: authHoldID, Source: AuthoritySource, Reason: "litigation",
	})
	require.NoError(t, err)
}

func activeHolds(t *testing.T, drv storage.StorageDriver, holdID string) []storage.ObjectHold {
	t.Helper()
	got, err := drv.Holds().ListAllActive(ownerCtx(), storage.HoldFilter{HoldID: holdID})
	require.NoError(t, err)
	return got
}

func auditEvents(t *testing.T, drv storage.StorageDriver, eventType string) []*storage.AuditEntry {
	t.Helper()
	all, _, err := drv.AuditLog().List(ownerCtx(), storage.AuditFilter{EventType: eventType})
	require.NoError(t, err)
	return all
}

// RunHoldAuthority pins that only the access authority acts under its
// source: a caller that is not the authority cannot release, place or
// erase as the authority, nor name it as the actor, and nothing changes
// when it tries; the authority still releases its own hold; operator
// holds are placed and released by any caller as before.
func RunHoldAuthority(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	fresh := func(t *testing.T) (*Service, storage.StorageDriver) {
		t.Helper()
		drv := newDriver(t)
		svc := New(drv, nil, nil, nil, "", nil)
		seedAuthorityHold(t, svc, drv)
		return svc, drv
	}

	t.Run("release under the authority source is refused", func(t *testing.T) {
		svc, drv := fresh(t)
		for name, opts := range map[string]ReleaseHoldOptions{
			"by object":     {HoldID: authHoldID, ObjectID: authHoldObject, Source: AuthoritySource, Reason: "try"},
			"by source key": {HoldID: authHoldID, SourceKey: authHoldKey, Source: AuthoritySource, Reason: "try"},
			"by hold id":    {HoldID: authHoldID, Source: AuthoritySource, Reason: "try"},
			"padded source": {HoldID: authHoldID, Source: " " + AuthoritySource + " ", Reason: "try"},
			"actor named":   {HoldID: authHoldID, ReleasedBy: AuthoritySource, Reason: "try"},
			"operator":      {HoldID: authHoldID, Reason: "try"},
		} {
			n, err := svc.ReleaseHold(ownerCtx(), opts)
			require.Error(t, err, name)
			assert.Zero(t, n, name)
		}
		_, err := svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: authHoldID, Source: AuthoritySource})
		require.ErrorIs(t, err, ErrNotAuthority)
		assert.Len(t, activeHolds(t, drv, authHoldID), 1, "the authority's hold stays in force")
		assert.Empty(t, auditEvents(t, drv, "hold.released"))
	})

	t.Run("the authority releases its own hold", func(t *testing.T) {
		svc, drv := fresh(t)
		n, err := svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{
			HoldID: authHoldID, ObjectID: authHoldObject, Source: AuthoritySource, Reason: "closed",
		})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Empty(t, activeHolds(t, drv, authHoldID))
		rel := auditEvents(t, drv, "hold.released")
		require.Len(t, rel, 1)
		assert.Equal(t, AuthoritySource, rel[0].Actor)
	})

	t.Run("place under the authority source is refused", func(t *testing.T) {
		svc, drv := fresh(t)
		for name, opts := range map[string]PlaceHoldOptions{
			"authority source": {ObjectID: authHoldObject, HoldID: "h-claimed", Source: AuthoritySource, Reason: "r"},
			"other source":     {ObjectID: authHoldObject, HoldID: "h-claimed", Source: "regulator", Reason: "r"},
			"actor named":      {ObjectID: authHoldObject, HoldID: "h-claimed", PlacedBy: "BOS", Reason: "r"},
		} {
			_, err := svc.PlaceHold(ownerCtx(), opts)
			require.ErrorIs(t, err, ErrNotAuthority, name)
		}
		assert.Empty(t, activeHolds(t, drv, "h-claimed"))
	})

	t.Run("erase under the authority source is refused", func(t *testing.T) {
		svc, drv := fresh(t)
		_, err := svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{HoldID: authHoldID, Source: AuthoritySource})
		require.NoError(t, err)
		for name, opts := range map[string]EraseBySourceOptions{
			"authority source": {SourceKey: authHoldKey, Tombstone: true, Source: AuthoritySource},
			"actor named":      {SourceKey: authHoldKey, Tombstone: true, ErasedBy: AuthoritySource},
		} {
			_, err := svc.EraseBySourceKey(ownerCtx(), opts)
			require.ErrorIs(t, err, ErrNotAuthority, name)
		}
		_, err = drv.Objects().Get(ownerCtx(), authHoldObject)
		require.NoError(t, err, "nothing erased")
		erased, err := drv.Tombstones().Exists(ownerCtx(), authHoldKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone written")
	})

	t.Run("the operator releases a hold of any source but the authority's", func(t *testing.T) {
		svc, drv := fresh(t)
		// Stored before only the authority could name a source other than
		// the operator's: a third source's hold beside the authority's, and
		// one alone, under ids the operator holds nothing under.
		for _, h := range []storage.ObjectHold{
			{ObjectID: authHoldObject, HoldID: authHoldID, Source: "legal", Reason: "counsel", PlacedBy: "legal"},
			{ObjectID: authHoldObject, HoldID: "legal-1", Source: "Legal", Reason: "counsel", PlacedBy: "legal"},
		} {
			h.PlacedAt = time.Now().UTC()
			stored, err := drv.Holds().Place(ownerCtx(), &h)
			require.NoError(t, err)
			require.True(t, stored)
		}

		n, err := svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: authHoldID, Reason: "settled"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assertHoldSources(t, drv, authHoldID, AuthoritySource)

		n, err = svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: "legal-1", ObjectID: authHoldObject, Reason: "settled"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Empty(t, activeHolds(t, drv, "legal-1"))

		n, err = svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{HoldID: "legal-1", Source: AuthoritySource})
		require.NoError(t, err)
		assert.Zero(t, n, "the authority releases its own holds only")
	})

	t.Run("operator erasure of an authority record is refused", func(t *testing.T) {
		svc, drv := fresh(t)
		_, err := svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{HoldID: authHoldID, Source: AuthoritySource})
		require.NoError(t, err)
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: "o-record-plain-key", Type: "document", Status: storage.ObjectStatusActive, RawContent: "minutes",
			TextContent: "minutes", Source: AuthoritySource, SourceKey: "https://example.com/minutes", CreatedAt: now, UpdatedAt: now,
		}))
		for name, opts := range map[string]EraseBySourceOptions{
			"its address":            {SourceKey: authHoldKey, Tombstone: true},
			"its address, operator":  {SourceKey: authHoldKey, Tombstone: true, Source: "operator"},
			"its address, any case":  {SourceKey: "BOS://core.documents/doc_authority", Tombstone: true},
			"a key its record holds": {SourceKey: "https://example.com/minutes", Tombstone: true},
		} {
			_, err := svc.EraseBySourceKey(ownerCtx(), opts)
			require.ErrorIs(t, err, ErrNotAuthority, name)
		}
		for _, id := range []string{authHoldObject, "o-record-plain-key"} {
			_, err = drv.Objects().Get(ownerCtx(), id)
			require.NoError(t, err, "%s is not erased", id)
		}
		for _, key := range []string{authHoldKey, "BOS://core.documents/doc_authority", "https://example.com/minutes"} {
			erased, err := drv.Tombstones().Exists(ownerCtx(), key)
			require.NoError(t, err)
			assert.False(t, erased, "no tombstone on %s", key)
		}

		res, err := svc.EraseBySourceKey(WithAuthority(ownerCtx()), EraseBySourceOptions{
			SourceKey: authHoldKey, Tombstone: true, Source: AuthoritySource,
		})
		require.NoError(t, err, "the authority erases its own record")
		assert.Equal(t, []string{authHoldObject}, res.DeletedIDs)
	})

	t.Run("owner then authority under the same hold id: each keeps its own", func(t *testing.T) {
		svc, drv := fresh(t)
		_, err := svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: authHoldObject, HoldID: "case-42", Reason: "review"})
		require.NoError(t, err)
		placed, err := svc.PlaceHold(WithAuthority(ownerCtx()), PlaceHoldOptions{
			ObjectID: authHoldObject, HoldID: "case-42", Source: AuthoritySource, Reason: "litigation",
		})
		require.NoError(t, err)
		require.Len(t, placed, 1)
		assert.Equal(t, AuthoritySource, placed[0].Source, "the answer names the hold stored")
		assertHoldSources(t, drv, "case-42", "operator", AuthoritySource)
		assert.Equal(t, placed[0].ID, holdOf(t, drv, "case-42", AuthoritySource).ID, "the answered hold is the stored one")

		n, err := svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: "case-42", ObjectID: authHoldObject, Reason: "done"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assertHoldSources(t, drv, "case-42", AuthoritySource)

		n, err = svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: "case-42", ObjectID: authHoldObject, Reason: "again"})
		require.ErrorIs(t, err, ErrHoldAuthority, "only the authority's hold is left")
		assert.Zero(t, n)
		assertHoldSources(t, drv, "case-42", AuthoritySource)

		n, err = svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{HoldID: "case-42", Source: AuthoritySource, Reason: "closed"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Empty(t, activeHolds(t, drv, "case-42"))
	})

	t.Run("authority then owner under the same hold id: each keeps its own", func(t *testing.T) {
		svc, drv := fresh(t)
		_, err := svc.PlaceHold(WithAuthority(ownerCtx()), PlaceHoldOptions{
			ObjectID: authHoldObject, HoldID: "case-42", Source: AuthoritySource, Reason: "litigation",
		})
		require.NoError(t, err)
		placed, err := svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: authHoldObject, HoldID: "case-42", Reason: "review"})
		require.NoError(t, err)
		require.Len(t, placed, 1)
		assert.Equal(t, "operator", placed[0].Source)
		assertHoldSources(t, drv, "case-42", AuthoritySource, "operator")

		n, err := svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{HoldID: "case-42", Source: AuthoritySource, Reason: "closed"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assertHoldSources(t, drv, "case-42", "operator")

		n, err = svc.ReleaseHold(WithAuthority(ownerCtx()), ReleaseHoldOptions{HoldID: "case-42", Source: AuthoritySource, Reason: "again"})
		require.NoError(t, err, "the authority releasing again changes nothing")
		assert.Zero(t, n)
		assertHoldSources(t, drv, "case-42", "operator")

		n, err = svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: "case-42", Reason: "done"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Empty(t, activeHolds(t, drv, "case-42"))
	})

	t.Run("placing a hold again answers the hold in force", func(t *testing.T) {
		svc, drv := fresh(t)
		first := holdOf(t, drv, authHoldID, AuthoritySource)
		placed, err := svc.PlaceHold(WithAuthority(ownerCtx()), PlaceHoldOptions{
			ObjectID: authHoldObject, HoldID: authHoldID, Source: AuthoritySource, Reason: "litigation, again",
		})
		require.NoError(t, err)
		require.Len(t, placed, 1)
		assert.Equal(t, first.ID, placed[0].ID)
		assert.Equal(t, first.Reason, placed[0].Reason, "the stored reason, not the one sent")
		assert.Len(t, activeHolds(t, drv, authHoldID), 1)
		assert.Len(t, auditEvents(t, drv, "hold.placed"), 1, "no second placement recorded")
	})

	t.Run("operator holds are unchanged", func(t *testing.T) {
		svc, drv := fresh(t)
		placed, err := svc.PlaceHold(ownerCtx(), PlaceHoldOptions{ObjectID: authHoldObject, HoldID: "op-1", Reason: "review"})
		require.NoError(t, err)
		require.Len(t, placed, 1)
		assert.Equal(t, "operator", placed[0].Source)
		n, err := svc.ReleaseHold(ownerCtx(), ReleaseHoldOptions{HoldID: "op-1", Source: "operator", Reason: "done"})
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Empty(t, activeHolds(t, drv, "op-1"))
		assert.Len(t, activeHolds(t, drv, authHoldID), 1)
	})
}

// assertHoldSources checks the active holds under holdID carry exactly
// the sources given, in any order (two placements may share a
// millisecond).
func assertHoldSources(t *testing.T, drv storage.StorageDriver, holdID string, sources ...string) {
	t.Helper()
	got := activeHolds(t, drv, holdID)
	have := make([]string, 0, len(got))
	for _, h := range got {
		have = append(have, h.Source)
	}
	assert.ElementsMatch(t, sources, have)
}

// holdOf returns the active hold under holdID and source.
func holdOf(t *testing.T, drv storage.StorageDriver, holdID, source string) storage.ObjectHold {
	t.Helper()
	got, err := drv.Holds().ListAllActive(ownerCtx(), storage.HoldFilter{HoldID: holdID, Source: source})
	require.NoError(t, err)
	require.Len(t, got, 1)
	return got[0]
}

func TestHoldAuthority(t *testing.T) {
	RunHoldAuthority(t, storageutil.NewTestDriver)
}

// A bare context is never the authority.
func TestIsAuthority(t *testing.T) {
	assert.False(t, IsAuthority(context.Background()))
	assert.True(t, IsAuthority(WithAuthority(context.Background())))
}
