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
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// unreachableKeys is a key provider that is configured but down: every
// key operation fails with keys.ErrUnavailable.
type unreachableKeys struct{ keys.Provider }

func (unreachableKeys) Current(context.Context) (string, error) { return "", keys.ErrUnavailable }
func (unreachableKeys) Wrap(context.Context, string, []byte, []byte) ([]byte, string, error) {
	return nil, "", keys.ErrUnavailable
}
func (unreachableKeys) Unwrap(context.Context, string, []byte, []byte) ([]byte, error) {
	return nil, keys.ErrUnavailable
}

func keyedReceiver(drv storage.StorageDriver, kp keys.Provider) (*bosobligations.Receiver, *service.Service) {
	svc := service.NewWithOptions(drv, nil, nil, nil, "", nil, []service.Option{service.WithKeyProvider(kp)}, config.Config{})
	return bosobligations.NewReceiver(svc), svc
}

// The owner's erase is complete or not done: an erase obligation that
// meets a sealed set note while the key is down stays pending (accepted,
// no receipt), its subject left whole for the retry to find, and the
// same obligation sent again once the key is back erases the subject
// and the sealed note and only then says applied.
func TestEraseObligation_SealedNoteKeyDownStaysPending(t *testing.T) {
	RunSealedNoteKeyDownStaysPending(t, storageutil.NewTestDriver)
}

func RunSealedNoteKeyDownStaysPending(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	keyed, keyedSvc := keyedReceiver(drv, kp)
	down, _ := keyedReceiver(drv, unreachableKeys{kp})

	const page = "https://example.com/erase-sealed-note"
	subj := page + storage.SelectionKeyMark + "h1"
	now := time.Now().UTC().Truncate(time.Second)
	hl := storage.KnowledgeObject{
		ID: "o-sealed-hl", Type: "note", RawContent: "quote h1", Source: page, SourceKey: subj,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}
	storage.QuoteAnchor{Exact: "quote h1"}.SetOn(&hl.Metadata)
	require.NoError(t, service.EncryptObject(ctx, kp, &hl, "", nil))
	require.NoError(t, drv.Objects().Create(ctx, &hl))
	_, err = keyedSvc.SetPageNote(ctx, page, "SEALED-NOTE-CANARY", 0)
	require.NoError(t, err)
	has, err := drv.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	require.True(t, has, "fixture: the note is sealed")

	req := bosobligations.Request{ID: "ob-erase-sealed", Kind: "erase", Subjects: []string{subj}, EffectiveAt: now.Format(time.RFC3339)}

	st, code, err := down.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, code)
	assert.Equal(t, bosobligations.StateAccepted, st.State, "pending, not done")
	assert.Nil(t, st.Receipt, "no receipt while the note cannot be erased")
	assert.NotContains(t, st.Message, page)
	_, err = drv.Objects().Get(ctx, hl.ID)
	require.NoError(t, err, "the subject is left whole for the retry to find its page")
	assert.True(t, hasSealedNote(t, drv), "the sealed note is not touched")
	tomb, err := drv.Tombstones().Exists(ctx, subj)
	require.NoError(t, err)
	assert.False(t, tomb, "no tombstone for an erase not done")
	got, err := down.Status(ctx, req.ID)
	require.NoError(t, err)
	assert.Equal(t, bosobligations.StateAccepted, got.State)
	assert.Nil(t, got.Receipt)

	again, code, err := down.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusAccepted, code, "still pending while the key is down")
	assert.Equal(t, bosobligations.StateAccepted, again.State)

	st, code, err = keyed.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, bosobligations.StateApplied, st.State)
	require.NotNil(t, st.Receipt)
	assert.Equal(t, int64(1), st.Receipt.Counts.Objects)
	_, err = drv.Objects().Get(ctx, hl.ID)
	assert.True(t, errors.Is(err, storage.ErrNotFound), "the subject is erased")
	has, err = drv.PageNotes().HasSealed(ctx)
	require.NoError(t, err)
	assert.False(t, has, "the sealed note is erased")
	got, err = keyed.Status(ctx, req.ID)
	require.NoError(t, err)
	assert.Equal(t, bosobligations.StateApplied, got.State)

	replay, code, err := keyed.Apply(ctx, req)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, bosobligations.StateApplied, replay.State)
	require.NotNil(t, replay.Receipt, "an applied obligation replays its receipt")
	assert.Equal(t, st.Receipt.CompletedAt, replay.Receipt.CompletedAt, "replayed, not run again")
	assert.Equal(t, st.Receipt.Digest, replay.Receipt.Digest)
}

func hasSealedNote(t *testing.T, drv storage.StorageDriver) bool {
	t.Helper()
	has, err := drv.PageNotes().HasSealed(context.Background())
	require.NoError(t, err)
	return has
}

// lateSealedNotes is a page notes store whose first HasSealed answer
// writes a sealed note (through write) and reports none, as a check
// made just before the note was stored would; the next falseFor-1
// answers report none too, then it reports what is stored. The note
// arrives between the obligation's check and the erase.
type lateSealedNotes struct {
	storage.PageNoteStore
	write    func()
	falseFor int
	calls    int
}

func (s *lateSealedNotes) HasSealed(ctx context.Context) (bool, error) {
	s.calls++
	if s.calls == 1 {
		s.write()
	}
	if s.calls <= s.falseFor {
		return false, nil
	}
	return s.PageNoteStore.HasSealed(ctx)
}

type lateSealedDriver struct {
	storage.StorageDriver
	notes *lateSealedNotes
}

func (d lateSealedDriver) PageNotes() storage.PageNoteStore { return d.notes }

// The key is down throughout, and a sealed note is stored just after
// the obligation checked that none is (the store answers the check as it
// stood before the write). The note the key cannot name, caught by the
// erase's own check or by its note deletion, leaves the obligation
// pending with no receipt and the subject whole; the same obligation
// sent again with the key erases the subject and the note and says
// applied. Never applied with the note left.
func TestEraseObligation_SealedNoteStoredAfterCheckStaysPending(t *testing.T) {
	RunSealedNoteStoredAfterCheckStaysPending(t, storageutil.NewTestDriver)
}

func RunSealedNoteStoredAfterCheckStaysPending(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	// The obligation's own reads come first: the subject's check (the
	// two pages' notes, then the sealed note check) and the receiver's
	// sealed note check, four answers; then the erase reads the two
	// pages' notes, checks the sealed notes (the 7th answer) and
	// deletes the notes (the 8th).
	for _, tc := range []struct {
		name     string
		falseFor int
	}{
		{"caught by the erase's check", 6},
		{"caught by the note deletion", 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
			drv := newDriver(t)
			kp, err := keys.NewMemory("k1")
			require.NoError(t, err)
			keyed, keyedSvc := keyedReceiver(drv, kp)

			const page = "https://example.com/erase-late-sealed-note"
			subj := page + storage.SelectionKeyMark + "h1"
			now := time.Now().UTC().Truncate(time.Second)
			hl := storage.KnowledgeObject{
				ID: "o-late-hl", Type: "note", RawContent: "quote h1", Source: page, SourceKey: subj,
				Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
			}
			storage.QuoteAnchor{Exact: "quote h1"}.SetOn(&hl.Metadata)
			require.NoError(t, service.EncryptObject(ctx, kp, &hl, "", nil))
			require.NoError(t, drv.Objects().Create(ctx, &hl))
			notes := &lateSealedNotes{PageNoteStore: drv.PageNotes(), falseFor: tc.falseFor, write: func() {
				_, err := keyedSvc.SetPageNote(ctx, page, "LATE-SEALED-CANARY", 0)
				require.NoError(t, err)
			}}
			down, _ := keyedReceiver(lateSealedDriver{StorageDriver: drv, notes: notes}, unreachableKeys{kp})

			req := bosobligations.Request{ID: "ob-erase-late", Kind: "erase", Subjects: []string{subj}, EffectiveAt: now.Format(time.RFC3339)}
			st, code, err := down.Apply(ctx, req)
			require.NoError(t, err)
			assert.Equal(t, http.StatusAccepted, code)
			assert.Equal(t, bosobligations.StateAccepted, st.State, "pending, never applied with the note left")
			assert.Nil(t, st.Receipt)
			require.Greater(t, notes.calls, tc.falseFor, "fixture: the late note was looked for after the check")
			_, err = drv.Objects().Get(ctx, hl.ID)
			require.NoError(t, err, "the subject is left whole for the retry to find its page")
			require.True(t, hasSealedNote(t, drv), "fixture: the late note is stored, sealed")
			got, err := keyed.Status(ctx, req.ID)
			require.NoError(t, err)
			assert.Equal(t, bosobligations.StateAccepted, got.State)

			st, code, err = keyed.Apply(ctx, req)
			require.NoError(t, err)
			assert.Equal(t, http.StatusOK, code)
			assert.Equal(t, bosobligations.StateApplied, st.State)
			require.NotNil(t, st.Receipt)
			assert.Equal(t, int64(1), st.Receipt.Counts.Objects)
			_, err = drv.Objects().Get(ctx, hl.ID)
			assert.True(t, errors.Is(err, storage.ErrNotFound), "the subject is erased")
			assert.False(t, hasSealedNote(t, drv), "the sealed note is erased")
		})
	}
}

// With the key down and a sealed set note stored, an erase obligation
// whose first subject the sealed note would stop and whose second is
// held answers the hold (409), not pending: every subject is checked
// for holds before the obligation is left pending. Nothing is erased.
func TestEraseObligation_SealedNoteKeyDownHoldOnLaterSubjectIs409(t *testing.T) {
	RunSealedNoteKeyDownHoldOnLaterSubjectIs409(t, storageutil.NewTestDriver)
}

func RunSealedNoteKeyDownHoldOnLaterSubjectIs409(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	drv := newDriver(t)
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	_, keyedSvc := keyedReceiver(drv, kp)
	down, _ := keyedReceiver(drv, unreachableKeys{kp})

	now := time.Now().UTC().Truncate(time.Second)
	mk := func(id, page string) storage.KnowledgeObject {
		o := storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "quote " + id, Source: page, SourceKey: page + storage.SelectionKeyMark + id,
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		require.NoError(t, service.EncryptObject(ctx, kp, &o, "", nil))
		require.NoError(t, drv.Objects().Create(ctx, &o))
		return o
	}
	first := mk("o-sealed-first", "https://example.com/sealed-first")
	held := mk("o-held-later", "https://example.com/held-later")
	_, err = keyedSvc.SetPageNote(ctx, first.Source, "SEALED-CANARY", 0)
	require.NoError(t, err)
	_, err = keyedSvc.PlaceHold(ctx, service.PlaceHoldOptions{ObjectID: held.ID, HoldID: "lh-later", Reason: "litigation"})
	require.NoError(t, err)

	req := bosobligations.Request{ID: "ob-sealed-then-held", Kind: "erase", Subjects: []string{first.SourceKey, held.SourceKey},
		EffectiveAt: now.Format(time.RFC3339)}
	_, code, err := down.Apply(ctx, req)
	require.Error(t, err)
	assert.Equal(t, http.StatusConflict, code)
	var oe *bosobligations.Error
	require.True(t, errors.As(err, &oe), "an obligation error: %v", err)
	assert.Equal(t, bosobligations.CodeHoldInForce, oe.Code)
	for _, o := range []storage.KnowledgeObject{first, held} {
		_, err = drv.Objects().Get(ctx, o.ID)
		require.NoError(t, err, "%s not erased", o.ID)
	}
	assert.True(t, hasSealedNote(t, drv), "the sealed note is not touched")
}
