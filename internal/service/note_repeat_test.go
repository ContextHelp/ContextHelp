package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	noteRepeatKey    = "page:sealed-note"
	noteRepeatOwner  = "the owner's own reading of it"
	noteRepeatSecond = "a second thought, sealed too"
	noteRepeatWriter = "prn_note_writer"
)

// assertSealedNote checks that encrypted object id holds want as its
// note, sealed: the stored row carries ciphertext, never the note in
// clear, and the owner's decrypted read gives want back.
func assertSealedNote(t *testing.T, svc *Service, drv storage.StorageDriver, id, want string) {
	t.Helper()
	stored, err := drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	require.True(t, stored.Encrypted, "fixture: the object is encrypted")
	assert.NotContains(t, stored.InboxNote, want, "note stored in clear on an encrypted object")
	assert.True(t, strings.HasPrefix(stored.InboxNote, keys.FieldCiphertextPrefix), "note not sealed: %q", stored.InboxNote)
	require.NoError(t, svc.DecryptObject(ownerCtx(), stored))
	assert.Equal(t, want, stored.InboxNote)
}

// RunNoteSealedOnRepeat pins that a note sent on a repeat of an
// encrypted capture is sealed as the object's encryption seals a note,
// on drv's backend: the owner's note still replaces the stored one,
// as on any repeat, but never lands in clear. Whether the repeat
// reaches the object through a content-hash reinforce, a keyed repeat
// settled at submission, a keyed job whose body is kept, or a keyed job
// on the pipeline path, the stored note is ciphertext that opens to the
// owner's note.
func RunNoteSealedOnRepeat(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("content hash reinforce", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true}, false)
		// Only an encrypted repeat merges: its keyed hash matches; a
		// plaintext capture of the same content gets its own object.
		again := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, Note: noteRepeatOwner}, false)
		require.Equal(t, enc, again, "fixture: the encrypted repeat reinforces the encrypted object")
		assertSealedNote(t, svc, drv, enc, noteRepeatOwner)
	})

	t.Run("keyed repeat at submission", func(t *testing.T) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, SourceKey: noteRepeatKey, Note: noteRepeatOwner}, true)
		assertSealedNote(t, svc, drv, enc, noteRepeatOwner)
		again := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, SourceKey: noteRepeatKey, Note: noteRepeatSecond}, true)
		require.Equal(t, enc, again, "fixture: the repeat settles on the encrypted object")
		assertSealedNote(t, svc, drv, enc, noteRepeatSecond)
	})

	for name, replace := range map[string]bool{"keyed job, body kept": true, "keyed job, pipeline path": false} {
		t.Run(name, func(t *testing.T) {
			drv := newDriver(t)
			svc, run := encAnchorEnv(t, drv)
			enc := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, Encrypt: true, SourceKey: noteRepeatKey}, replace)
			again := enqueueAndRun(t, svc, run, &storage.Job{ID: "j-keyed-note", Payload: encAnchorText, UserSourceKey: noteRepeatKey, UserNote: noteRepeatOwner}, replace)
			require.Equal(t, enc, again, "fixture: the repeat updates the encrypted object")
			assertSealedNote(t, svc, drv, enc, noteRepeatOwner)
		})
	}
}

func TestNoteSealedOnRepeat_SQLite(t *testing.T) {
	RunNoteSealedOnRepeat(t, storageutil.NewTestDriver)
}

// noteWriterCtx is the context of the writer principal, granted the objects
// of typ: a restricted viewer that sees them.
func noteWriterCtx(t *testing.T, svc *Service, drv storage.StorageDriver, typ string) context.Context {
	t.Helper()
	sharingtest.EnsurePrincipal(t, drv, noteRepeatWriter, storage.PrincipalKindPerson, authn.RoleWriter)
	sharingtest.Grant(t, drv, sharing.Policy{Name: "note-writer", Data: "type==" + typ, Fields: map[string][]string{typ: {sharing.FieldAll}}}, noteRepeatWriter)
	v, err := svc.viewerOf(context.Background(), noteRepeatWriter, "")
	require.NoError(t, err)
	require.False(t, v.IsUnrestricted(), "fixture: the writer is restricted")
	return sharing.WithViewer(context.Background(), v)
}

// RunRestrictedNoteKeepsOwnerNote pins that a restricted caller's note
// never replaces the owner's, on drv's backend: the caller sees the
// object (it is shared with it) and repeats it with a note, through a
// keyed submission, a repeat settled with no job, a keyed job whose body
// is kept, a keyed job on the pipeline path, or a content-hash
// reinforce. The caller's answer is the one it gets today (the object,
// or a completed job on it); the stored note stays the owner's, neither
// replaced by the caller's nor blanked by the copy it reads, which never
// carries the owner's note.
func RunRestrictedNoteKeepsOwnerNote(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	const theirs = "the writer's note"
	setup := func(t *testing.T) (*Service, storage.StorageDriver, func(string, bool) *storage.Job, string, context.Context) {
		drv := newDriver(t)
		svc, run := encAnchorEnv(t, drv)
		id := submitAndRun(t, svc, run, AnalyzeRequest{Content: encAnchorText, SourceKey: noteRepeatKey, Note: noteRepeatOwner}, true)
		obj, err := drv.Objects().Get(ownerCtx(), id)
		require.NoError(t, err)
		require.Equal(t, noteRepeatOwner, obj.InboxNote, "fixture: the owner's note is stored")
		obj.Type = "note"
		require.NoError(t, drv.Objects().Update(ownerCtx(), obj))
		return svc, drv, run, id, noteWriterCtx(t, svc, drv, obj.Type)
	}
	ownerNoteKept := func(t *testing.T, drv storage.StorageDriver, id string) {
		t.Helper()
		obj, err := drv.Objects().Get(ownerCtx(), id)
		require.NoError(t, err)
		assert.Equal(t, noteRepeatOwner, obj.InboxNote, "a restricted caller's note replaced the owner's")
	}

	// The copy a restricted caller reads carries no content hash, so its
	// keyed repeat is settled by a job, not at submission.
	t.Run("keyed submission", func(t *testing.T) {
		svc, drv, run, id, wctx := setup(t)
		res, err := svc.AnalyzeSubmission(wctx, AnalyzeRequest{
			Type: "text", Pipeline: "regr", Source: encAnchorPage, SuppliedContent: true,
			Content: encAnchorText, SourceKey: noteRepeatKey, Note: theirs,
		})
		require.NoError(t, err)
		got := res.ObjectID
		if res.JobID != "" {
			got = completed(t, run(res.JobID, true))
		}
		assert.Equal(t, id, got, "the caller's answer is the object it repeated")
		ownerNoteKept(t, drv, id)
	})

	// A repeat settled on the stored object with no job, as the caller
	// sees the object.
	t.Run("repeat settled without a job", func(t *testing.T) {
		svc, drv, _, id, wctx := setup(t)
		seen, err := svc.Store(wctx).Objects().Get(wctx, id)
		require.NoError(t, err)
		require.NoError(t, svc.applyRepeat(wctx, AnalyzeRequest{}, seen, storageutil.Submission{Note: theirs}, true))
		ownerNoteKept(t, drv, id)
	})

	for name, replace := range map[string]bool{"keyed job, body kept": true, "keyed job, pipeline path": false} {
		t.Run(name, func(t *testing.T) {
			svc, drv, run, id, _ := setup(t)
			got := enqueueAndRun(t, svc, run, &storage.Job{ID: "j-writer-keyed", Payload: encAnchorText, UserSourceKey: noteRepeatKey, UserNote: theirs, UserPrincipal: noteRepeatWriter}, replace)
			assert.Equal(t, id, got, "the caller's job completes on the object")
			ownerNoteKept(t, drv, id)
		})
	}

	t.Run("content hash reinforce", func(t *testing.T) {
		svc, drv, run, id, _ := setup(t)
		got := enqueueAndRun(t, svc, run, &storage.Job{ID: "j-writer-hash", Payload: encAnchorText, UserNote: theirs, UserPrincipal: noteRepeatWriter}, false)
		assert.Equal(t, id, got, "the caller's job completes on the object")
		ownerNoteKept(t, drv, id)
	})
}

func TestRestrictedNoteKeepsOwnerNote_SQLite(t *testing.T) {
	RunRestrictedNoteKeepsOwnerNote(t, storageutil.NewTestDriver)
}
