package bosobligations_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/bosobligations"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// An erase obligation is all or nothing across its subjects: when a
// later subject's page note is held (another capture of its page is
// under an active hold), the obligation answers 409 hold_in_force and
// no subject is erased, the earlier one's objects, page note and
// tombstone included.
func TestEraseObligation_PageNoteHoldOnLaterSubjectErasesNothing(t *testing.T) {
	RunPageNoteHoldOnLaterSubjectErasesNothing(t, storageutil.NewTestDriver)
}

func RunPageNoteHoldOnLaterSubjectErasesNothing(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	_, svc := keyedReceiver(drv, kp)
	rcv := bosobligations.NewOwnerReceiver(svc)

	const firstPage, heldPage = "https://example.com/hold-first", "https://example.com/hold-second"
	s1, s2 := firstPage+storage.SelectionKeyMark+"h1", heldPage+storage.SelectionKeyMark+"h2"
	sibling := heldPage + storage.SelectionKeyMark + "h3"
	now := time.Now().UTC().Truncate(time.Second)
	mk := func(id, page, subj string) storage.KnowledgeObject {
		o := storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "quote " + id, Source: page, SourceKey: subj,
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		require.NoError(t, drv.Objects().Create(ctx, &o))
		return o
	}
	a := mk("o-hold-first", firstPage, s1)
	b := mk("o-hold-second", heldPage, s2)
	c := mk("o-hold-sibling", heldPage, sibling)
	for _, page := range []string{firstPage, heldPage} {
		_, err = svc.SetPageNote(ctx, page, "NOTE-CANARY", 0)
		require.NoError(t, err)
	}
	_, err = svc.PlaceHold(ctx, service.PlaceHoldOptions{ObjectID: c.ID, HoldID: "lh-sibling", Reason: "litigation"})
	require.NoError(t, err)

	req := bosobligations.Request{ID: "ob-held-page", Kind: "erase", Subjects: []string{s1, s2}, EffectiveAt: now.Format(time.RFC3339), Tombstone: true}
	_, code, err := rcv.Apply(ctx, req)
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, code)
	var oe *bosobligations.Error
	require.True(t, errors.As(err, &oe), "an obligation error: %v", err)
	assert.Equal(t, bosobligations.CodeHoldInForce, oe.Code)

	for _, o := range []storage.KnowledgeObject{a, b, c} {
		_, err = drv.Objects().Get(ctx, o.ID)
		require.NoError(t, err, "%s not erased", o.ID)
	}
	for _, page := range []string{firstPage, heldPage} {
		_, err = drv.PageNotes().Get(ctx, page)
		require.NoError(t, err, "%s keeps its note", page)
	}
	for _, subj := range req.Subjects {
		tomb, err := drv.Tombstones().Exists(ctx, subj)
		require.NoError(t, err)
		assert.False(t, tomb, "%s not tombstoned", subj)
	}

	_, err = svc.ReleaseHold(ctx, service.ReleaseHoldOptions{ObjectID: c.ID, HoldID: "lh-sibling", Reason: "settled"})
	require.NoError(t, err)
	st, code, err := rcv.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, bosobligations.StateApplied, st.State)
	for _, page := range []string{firstPage, heldPage} {
		_, err = drv.PageNotes().Get(ctx, page)
		require.ErrorIs(t, err, storage.ErrNotFound, "%s note erased once the hold is released", page)
	}
}
