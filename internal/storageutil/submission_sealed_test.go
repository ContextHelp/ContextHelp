package storageutil

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func sealedNoteKeys(t *testing.T) NoteKeys {
	t.Helper()
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	return NoteKeys{Provider: kp}
}

func openNote(t *testing.T, k NoteKeys, obj *storage.KnowledgeObject) string {
	t.Helper()
	got, err := keys.DecryptFieldOrSpans(context.Background(), k.Provider, obj.InboxNote,
		[]byte("object:"+obj.ID+":inbox_note"), []byte("object:"+obj.ID+":inbox_note:span"))
	require.NoError(t, err)
	return got
}

// Apply has no key: on an encrypted object it leaves the stored note
// alone rather than write one in clear, and still applies the rest.
func TestSubmissionApplyLeavesNoteOnEncrypted(t *testing.T) {
	obj := &storage.KnowledgeObject{ID: "o1", Encrypted: true, InboxNote: "sealed"}
	fields := Submission{Note: "in clear", Data: map[string]any{"k": "v"}}.Apply(obj)
	assert.Equal(t, "sealed", obj.InboxNote)
	assert.Equal(t, []string{"metadata"}, fields)
}

// ApplySealed seals a note on an encrypted object as its scope sealed
// the capture's: whole for a whole scope or one naming the note, inline
// spans for a pattern scope, in clear for a scope that leaves the note
// out. The sealed note opens to the submission's.
func TestSubmissionApplySealedFollowsTheScope(t *testing.T) {
	ctx := context.Background()
	k := sealedNoteKeys(t)
	const note = "call ann@example.com about it"
	for _, c := range []struct {
		scope string
		check func(t *testing.T, stored string)
	}{
		{"", func(t *testing.T, stored string) {
			assert.True(t, strings.HasPrefix(stored, keys.FieldCiphertextPrefix), stored)
		}},
		{"inbox note", func(t *testing.T, stored string) {
			assert.True(t, strings.HasPrefix(stored, keys.FieldCiphertextPrefix), stored)
		}},
		{"email", func(t *testing.T, stored string) {
			assert.Contains(t, stored, "call ")
			assert.Contains(t, stored, keys.SpanCiphertextOpen)
			assert.NotContains(t, stored, "ann@example.com")
		}},
		{"raw content", func(t *testing.T, stored string) { assert.Equal(t, note, stored) }},
	} {
		t.Run("scope "+c.scope, func(t *testing.T) {
			obj := &storage.KnowledgeObject{ID: "o1", Encrypted: true, EncryptScope: c.scope}
			fields, err := Submission{Note: note}.ApplySealed(ctx, obj, k)
			require.NoError(t, err)
			assert.Equal(t, []string{"inbox_note"}, fields)
			c.check(t, obj.InboxNote)
			assert.Equal(t, note, openNote(t, k, obj))
		})
	}
}

// The note the object already holds, once opened, changes nothing.
func TestSubmissionApplySealedSameNoteUnchanged(t *testing.T) {
	ctx := context.Background()
	k := sealedNoteKeys(t)
	obj := &storage.KnowledgeObject{ID: "o1", Encrypted: true}
	_, err := Submission{Note: "kept"}.ApplySealed(ctx, obj, k)
	require.NoError(t, err)
	sealed := obj.InboxNote
	fields, err := Submission{Note: "kept"}.ApplySealed(ctx, obj, k)
	require.NoError(t, err)
	assert.Empty(t, fields)
	assert.Equal(t, sealed, obj.InboxNote)
}

// Without a key the note is never written in clear: ApplySealed fails
// and leaves the object as it was.
func TestSubmissionApplySealedWithoutKeyFails(t *testing.T) {
	obj := &storage.KnowledgeObject{ID: "o1", Encrypted: true, Tags: []storage.Tag{{Label: "a"}}}
	fields, err := Submission{Note: "in clear", Hints: []storage.Tag{{Label: "b"}}}.ApplySealed(context.Background(), obj, NoteKeys{})
	require.Error(t, err)
	assert.True(t, errors.Is(err, keys.ErrUnavailable), "%v", err)
	assert.Nil(t, fields)
	assert.Empty(t, obj.InboxNote)
	assert.Len(t, obj.Tags, 1)
}

// A plain object takes the note as Apply writes it.
func TestSubmissionApplySealedPlainObject(t *testing.T) {
	obj := &storage.KnowledgeObject{ID: "o1"}
	fields, err := Submission{Note: "plain"}.ApplySealed(context.Background(), obj, NoteKeys{})
	require.NoError(t, err)
	assert.Equal(t, []string{"inbox_note"}, fields)
	assert.Equal(t, "plain", obj.InboxNote)
}
