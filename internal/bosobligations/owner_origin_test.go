package bosobligations_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/bosaccess"
	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// originReceivers are the owner's and the access authority's receivers
// over one store, on an instance with the authority bound (its access
// state held, sharing.authority principal and scope set): the holds
// under its source are then the authority's alone to release.
func originReceivers(t *testing.T, drv storage.StorageDriver) (owner, authority *bosobligations.Receiver) {
	t.Helper()
	peer, err := bosaccess.Open(bosaccess.DeclaredProfile("test"), &bosaccess.MemStore{}, nil)
	require.NoError(t, err)
	cfg := config.Config{}
	cfg.Sharing.Authority.Principal = "prn_authority"
	cfg.Sharing.Authority.Scope = "bos://core.business_scopes/business_scopes_00000000000000000000000001"
	svc := service.NewWithOptions(drv, nil, nil, nil, "", nil, []service.Option{service.WithAuthorityAccess(peer)}, cfg)
	return bosobligations.NewOwnerReceiver(svc), bosobligations.NewReceiver(svc)
}

// unboundReceivers are the owner's and the authority's receivers over
// one store, on an instance with no access authority bound.
func unboundReceivers(drv storage.StorageDriver) (owner, authority *bosobligations.Receiver) {
	svc := service.NewWithOptions(drv, nil, nil, nil, "", nil, nil, config.Config{})
	return bosobligations.NewOwnerReceiver(svc), bosobligations.NewReceiver(svc)
}

func seedSubject(t *testing.T, drv storage.StorageDriver, id, subj string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: id, Type: "note", RawContent: "record " + id, Source: "test", SourceKey: subj,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
}

// effectiveAt is one time for the whole run: a request built twice must be
// the same body, and a clock read per call differs across a second.
var effectiveAt = time.Now().UTC().Format(time.RFC3339)

func obligation(id, kind, hold string, subjects ...string) bosobligations.Request {
	return bosobligations.Request{ID: id, Kind: kind, Hold: hold, Subjects: subjects, EffectiveAt: effectiveAt, Tombstone: kind == bosobligations.KindErase}
}

// An obligation the owner applies is the operator's: its erasure's
// tombstone source and audit actor and the holds it places say so,
// never the access authority's.
func TestOwnerObligationIsTheOperators(t *testing.T) {
	RunOwnerObligationIsTheOperators(t, storageutil.NewTestDriver)
}

func RunOwnerObligationIsTheOperators(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	owner, _ := originReceivers(t, drv)
	const erased, held = "https://example.com/owner-erased", "https://example.com/owner-held"
	seedSubject(t, drv, "o-owner-erased", erased)
	seedSubject(t, drv, "o-owner-held", held)

	st, code, err := owner.Apply(ctx, obligation("ob-owner-erase", bosobligations.KindErase, "", erased))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, bosobligations.StateApplied, st.State)

	tomb, err := drv.Tombstones().Get(ctx, erased)
	require.NoError(t, err)
	assert.Equal(t, storage.ObligationOriginOwner, tomb.Source)
	assert.Equal(t, storage.ObligationOriginOwner, tomb.ErasedBy)
	assert.Equal(t, "ob-owner-erase", tomb.ObligationID)
	entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{})
	require.NoError(t, err)
	var actors []string
	for _, e := range entries {
		if e.EventType == "object.erased" && e.ObjectID == erased {
			actors = append(actors, e.Actor)
		}
	}
	assert.Equal(t, []string{storage.ObligationOriginOwner}, actors, "the erasure's audit actor")

	_, code, err = owner.Apply(ctx, obligation("ob-owner-hold", bosobligations.KindHold, "owner-hold-1", held))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	holds, err := drv.Holds().ListActiveBySourceKey(ctx, held)
	require.NoError(t, err)
	require.Len(t, holds, 1)
	assert.Equal(t, storage.ObligationOriginOwner, holds[0].Source)
	assert.Equal(t, storage.ObligationOriginOwner, holds[0].PlacedBy)
	assert.NotContains(t, holds[0].Reason, "bos")

	_, code, err = owner.Apply(ctx, obligation("ob-owner-release", bosobligations.KindRelease, "owner-hold-1", held))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code, "the owner releases its own hold")
	holds, err = drv.Holds().ListActiveBySourceKey(ctx, held)
	require.NoError(t, err)
	assert.Empty(t, holds)
}

// The owner cannot release a hold the access authority placed: the
// release is refused before any hold is released, its other subjects
// included, and the authority's hold stays in force.
func TestOwnerReleaseOfAuthorityHoldRefused(t *testing.T) {
	RunOwnerReleaseOfAuthorityHoldRefused(t, storageutil.NewTestDriver)
}

func RunOwnerReleaseOfAuthorityHoldRefused(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	owner, authority := originReceivers(t, drv)
	const mine, legal = "https://example.com/release-mine", "https://example.com/release-legal"
	seedSubject(t, drv, "o-release-mine", mine)
	seedSubject(t, drv, "o-release-legal", legal)

	_, code, err := owner.Apply(ctx, obligation("ob-mine", bosobligations.KindHold, "lh-1", mine))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	_, code, err = authority.Apply(ctx, obligation("ob-legal", bosobligations.KindHold, "lh-1", legal))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)

	st, code, err := owner.Apply(ctx, obligation("ob-release-both", bosobligations.KindRelease, "lh-1", mine, legal))
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, code)
	assert.Equal(t, bosobligations.CodeHoldInForce, st.Code)

	for _, subj := range []string{mine, legal} {
		holds, err := drv.Holds().ListActiveBySourceKey(ctx, subj)
		require.NoError(t, err)
		assert.Len(t, holds, 1, "%s: nothing released", subj)
	}
	held, err := drv.Holds().ListActiveBySourceKey(ctx, legal)
	require.NoError(t, err)
	assert.Equal(t, storage.ObligationOriginAuthority, held[0].Source)

	// An erase of the held subject stays refused.
	_, code, err = owner.Apply(ctx, obligation("ob-erase-legal", bosobligations.KindErase, "", legal))
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, code)
	_, err = drv.Objects().Get(ctx, "o-release-legal")
	require.NoError(t, err)
}

// With no access authority bound no obligation of the authority can
// reach the instance, so the owner releases the holds under its source
// too: a hold stored under it is not left in force for good.
func TestOwnerReleasesAuthorityHoldWhenNoneBound(t *testing.T) {
	RunOwnerReleasesAuthorityHoldWhenNoneBound(t, storageutil.NewTestDriver)
}

func RunOwnerReleasesAuthorityHoldWhenNoneBound(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	owner, authority := unboundReceivers(drv)
	const mine, legal = "https://example.com/unbound-mine", "https://example.com/unbound-legal"
	seedSubject(t, drv, "o-unbound-mine", mine)
	seedSubject(t, drv, "o-unbound-legal", legal)

	_, code, err := owner.Apply(ctx, obligation("ob-unbound-mine", bosobligations.KindHold, "lh-2", mine))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	_, code, err = authority.Apply(ctx, obligation("ob-unbound-legal", bosobligations.KindHold, "lh-2", legal))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)

	st, code, err := owner.Apply(ctx, obligation("ob-unbound-release", bosobligations.KindRelease, "lh-2", mine, legal))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, bosobligations.StateApplied, st.State)
	for _, subj := range []string{mine, legal} {
		holds, err := drv.Holds().ListActiveBySourceKey(ctx, subj)
		require.NoError(t, err)
		assert.Empty(t, holds, "%s: released", subj)
	}
}

// The owner's obligation ids and the access authority's are two id
// spaces: an id one takes is free for the other, the other's body is
// never refused as a reuse, and the authority's status shows only what
// the authority sent.
func TestOwnerAndAuthorityObligationIDsApart(t *testing.T) {
	RunOwnerAndAuthorityObligationIDsApart(t, storageutil.NewTestDriver)
}

func RunOwnerAndAuthorityObligationIDsApart(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	owner, authority := originReceivers(t, drv)
	const ownerSubj, authSubj = "https://example.com/ids-owner", "https://example.com/ids-authority"
	seedSubject(t, drv, "o-ids-owner", ownerSubj)
	seedSubject(t, drv, "o-ids-authority", authSubj)

	// The owner takes the id first; the authority's later order under it
	// is its own and runs.
	_, code, err := owner.Apply(ctx, obligation("shared-id", bosobligations.KindHold, "h-owner", ownerSubj))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	_, err = authority.Status(ctx, "shared-id")
	var oe *bosobligations.Error
	require.ErrorAs(t, err, &oe, "the owner's obligation is not the authority's to read")
	assert.Equal(t, bosobligations.CodeObligationUnknown, oe.Code)

	authReq := obligation("shared-id", bosobligations.KindHold, "h-authority", authSubj)
	st, code, err := authority.Apply(ctx, authReq)
	require.NoError(t, err, "not refused as a reuse of the owner's id")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, bosobligations.StateApplied, st.State)
	got, err := authority.Status(ctx, "shared-id")
	require.NoError(t, err)
	assert.Equal(t, bosobligations.SubjectDigest([]string{authSubj}), got.Receipt.Digest, "the authority's status is its own order")
	raw, _ := json.Marshal(got)
	assert.NotContains(t, string(raw), ownerSubj)

	// Each origin replays its own record; a reuse within one origin is
	// still refused.
	replay, code, err := owner.Apply(ctx, obligation("shared-id", bosobligations.KindHold, "h-owner", ownerSubj))
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, bosobligations.SubjectDigest([]string{ownerSubj}), replay.Receipt.Digest)
	_, code, err = owner.Apply(ctx, obligation("shared-id", bosobligations.KindHold, "h-other", ownerSubj))
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, code)
	_, code, err = authority.Apply(ctx, obligation("shared-id", bosobligations.KindHold, "h-other", authSubj))
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, code)

	// The holds each placed are its own.
	for subj, want := range map[string]string{ownerSubj: storage.ObligationOriginOwner, authSubj: storage.ObligationOriginAuthority} {
		holds, err := drv.Holds().ListActiveBySourceKey(ctx, subj)
		require.NoError(t, err)
		require.Len(t, holds, 1)
		assert.Equal(t, want, holds[0].Source, subj)
	}
}

// Erasing an access authority record is a change only the authority
// makes: the owner's erase obligation naming one, by an authority
// address or by a key a record is stored under, is refused, not
// permitted, before any subject is erased, its other subjects
// included. The authority's own erase obligation erases the record.
func TestOwnerEraseOfAuthorityRecordRefused(t *testing.T) {
	RunOwnerEraseOfAuthorityRecordRefused(t, storageutil.NewTestDriver)
}

func RunOwnerEraseOfAuthorityRecordRefused(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	owner, authority := originReceivers(t, drv)
	const plain, keyed = "https://example.com/erase-plain", "https://example.com/erase-keyed-record"
	const address = "bos://core.documents/documents_00000000000000000000000007"
	seedSubject(t, drv, "o-erase-plain", plain)
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "o-erase-record", Type: "note", RawContent: "authority record", Source: "bos", SourceKey: keyed,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))

	for name, subjects := range map[string][]string{
		"key a record is stored under": {plain, keyed},
		"authority address":            {plain, address},
	} {
		t.Run(name, func(t *testing.T) {
			st, code, err := owner.Apply(ctx, obligation("ob-erase-"+name, bosobligations.KindErase, "", subjects...))
			require.Error(t, err)
			assert.Equal(t, http.StatusForbidden, code)
			assert.Equal(t, bosobligations.CodeNotPermitted, st.Code)
			assert.Equal(t, bosobligations.StateFailed, st.State)
			for _, id := range []string{"o-erase-plain", "o-erase-record"} {
				_, gerr := drv.Objects().Get(ctx, id)
				require.NoError(t, gerr, "%s: nothing erased", id)
			}
			_, terr := drv.Tombstones().Get(ctx, plain)
			assert.ErrorIs(t, terr, storage.ErrNotFound, "no tombstone")
		})
	}

	st, code, err := authority.Apply(ctx, obligation("ob-erase-record", bosobligations.KindErase, "", keyed))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, bosobligations.StateApplied, st.State)
	_, err = drv.Objects().Get(ctx, "o-erase-record")
	assert.ErrorIs(t, err, storage.ErrNotFound, "the authority erases its record")
}
