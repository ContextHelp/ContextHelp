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

// sealedAfterNotes is a page notes store that reports no sealed note
// while gone says the first subject is still stored: the sealed note
// turns up for the erase only once that subject is erased, so the erase
// stops at the second subject.
type sealedAfterNotes struct {
	storage.PageNoteStore
	gone func() bool
}

func (s *sealedAfterNotes) HasSealed(ctx context.Context) (bool, error) {
	if !s.gone() {
		return false, nil
	}
	return s.PageNoteStore.HasSealed(ctx)
}

type sealedAfterDriver struct {
	storage.StorageDriver
	notes *sealedAfterNotes
}

func (d sealedAfterDriver) PageNotes() storage.PageNoteStore { return d.notes }

// A multi-subject erase that stops partway, at a sealed note the key
// cannot name, is pending (202, no receipt): the subject erased before
// the stop stays erased, its page's note included, and the one at the
// stop is whole. The same obligation sent again with the key is
// applied: the earlier subject, matching nothing now, is reported in
// Receipt.Absent, the other erased, and no note is left.
func TestEraseObligation_PartialStopThenApplied(t *testing.T) {
	RunPartialStopThenApplied(t, storageutil.NewTestDriver)
}

func RunPartialStopThenApplied(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	keyed, keyedSvc := keyedReceiver(drv, kp)

	const plainPage, sealedPage = "https://example.com/partial-first", "https://example.com/partial-second"
	first, second := plainPage+storage.SelectionKeyMark+"h1", sealedPage+storage.SelectionKeyMark+"h2"
	now := time.Now().UTC().Truncate(time.Second)
	mk := func(id, page, subj string) storage.KnowledgeObject {
		o := storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "quote " + id, Source: page, SourceKey: subj,
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		return o
	}
	a := mk("o-partial-first", plainPage, first)
	require.NoError(t, drv.Objects().Create(ctx, &a))
	b := mk("o-partial-second", sealedPage, second)
	require.NoError(t, service.EncryptObject(ctx, kp, &b, "", nil))
	require.NoError(t, drv.Objects().Create(ctx, &b))
	_, err = keyedSvc.SetPageNote(ctx, plainPage, "PLAIN-NOTE-CANARY", 0)
	require.NoError(t, err)
	_, err = keyedSvc.SetPageNote(ctx, sealedPage, "SEALED-NOTE-CANARY", 0)
	require.NoError(t, err)
	plainNote, err := drv.PageNotes().Get(ctx, plainPage)
	require.NoError(t, err)
	require.False(t, plainNote.Sealed, "fixture: the first page's note is plain")
	require.True(t, hasSealedNote(t, drv), "fixture: the second page's note is sealed")

	notes := &sealedAfterNotes{PageNoteStore: drv.PageNotes(), gone: func() bool {
		_, err := drv.Objects().Get(ctx, a.ID)
		return errors.Is(err, storage.ErrNotFound)
	}}
	down, _ := keyedReceiver(sealedAfterDriver{StorageDriver: drv, notes: notes}, unreachableKeys{kp})

	req := bosobligations.Request{ID: "ob-partial", Kind: "erase", Subjects: []string{first, second}, EffectiveAt: now.Format(time.RFC3339), Tombstone: true}
	st, code, err := down.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, code)
	assert.Equal(t, bosobligations.StateAccepted, st.State, "pending")
	assert.Nil(t, st.Receipt)
	_, err = drv.Objects().Get(ctx, a.ID)
	require.ErrorIs(t, err, storage.ErrNotFound, "the subject before the stop is erased")
	_, err = drv.PageNotes().Get(ctx, plainPage)
	require.ErrorIs(t, err, storage.ErrNotFound, "its page's note with it")
	_, err = drv.Objects().Get(ctx, b.ID)
	require.NoError(t, err, "the subject at the stop is whole")
	require.True(t, hasSealedNote(t, drv), "its sealed note is untouched")
	got, err := keyed.Status(ctx, req.ID)
	require.NoError(t, err)
	assert.Equal(t, bosobligations.StateAccepted, got.State)

	st, code, err = keyed.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, bosobligations.StateApplied, st.State)
	require.NotNil(t, st.Receipt)
	assert.Equal(t, []string{first}, st.Receipt.Absent, "the subject erased before the stop matches nothing now")
	assert.Equal(t, int64(1), st.Receipt.Counts.Objects)
	assert.Equal(t, bosobligations.SubjectDigest(req.Subjects), st.Receipt.Digest)
	_, err = drv.Objects().Get(ctx, b.ID)
	require.ErrorIs(t, err, storage.ErrNotFound)
	assert.False(t, hasSealedNote(t, drv), "no note is left")
	_, err = drv.PageNotes().Get(ctx, plainPage)
	require.ErrorIs(t, err, storage.ErrNotFound)
	for _, subj := range req.Subjects {
		tomb, err := drv.Tombstones().Exists(ctx, subj)
		require.NoError(t, err)
		assert.True(t, tomb, "%s tombstoned", subj)
	}
}
