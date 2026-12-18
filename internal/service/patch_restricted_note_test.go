package service

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// A restricted caller's object reads are rendered without the owner's
// note: its edit of a field it may change writes that copy back, and
// still keeps the note the owner wrote.
func TestPatchObject_RestrictedEditKeepsOwnerNote(t *testing.T) {
	svc, driver := pcEnv(t)
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), pcViewer, "", time.Now())
	require.NoError(t, err)
	ctx := sharing.WithViewer(context.Background(), v)

	got, err := svc.PatchObject(ctx, "pc-hl-2", ObjectPatch{Tags: &[]string{"shared"}, Subtype: strPtr("quote")})
	require.NoError(t, err)
	assert.Empty(t, got.InboxNote, "the viewer's answer has no note")

	stored := regrGet(t, driver, "pc-hl-2")
	assert.Equal(t, "note on pc-hl-2", stored.InboxNote)
	assert.Equal(t, "quote", stored.Subtype)
	require.Len(t, stored.Tags, 1)
	assert.Equal(t, "shared", stored.Tags[0].Label)

	// The owner's own edit still sets the note it sends.
	_, err = svc.PatchObject(ownerCtx(), "pc-hl-2", ObjectPatch{Subtype: strPtr("excerpt")})
	require.NoError(t, err)
	assert.Equal(t, "note on pc-hl-2", regrGet(t, driver, "pc-hl-2").InboxNote)
}

// The version is the owner's: a restricted caller's conditional edit is
// refused, whatever version it names (the current one included), with
// ErrOwnerOnlyField naming the version field and no version number, and
// nothing is written. Without the condition the same edit goes through.
func TestPatchObject_RestrictedIfVersionRefused(t *testing.T) {
	svc, driver := pcEnv(t)
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), pcViewer, "", time.Now())
	require.NoError(t, err)
	ctx := sharing.WithViewer(context.Background(), v)

	stored := regrGet(t, driver, "pc-hl-2")
	require.Positive(t, stored.Version)
	for _, want := range []int64{stored.Version, stored.Version + 1} {
		_, err = svc.PatchObject(ctx, "pc-hl-2", ObjectPatch{Subtype: strPtr("quote"), IfVersion: want})
		require.ErrorIs(t, err, ErrOwnerOnlyField)
		var field *OwnerOnlyFieldError
		require.ErrorAs(t, err, &field)
		assert.Equal(t, "version", field.Field)
		var mismatch *VersionMismatchError
		assert.NotErrorAs(t, err, &mismatch)
		assert.NotContains(t, err.Error(), strconv.FormatInt(stored.Version, 10))
		assert.NotContains(t, err.Error(), strconv.FormatInt(want, 10))
		after := regrGet(t, driver, "pc-hl-2")
		assert.Equal(t, stored.Version, after.Version, "a refused patch wrote")
		assert.Equal(t, stored.Subtype, after.Subtype)
	}

	got, err := svc.PatchObject(ctx, "pc-hl-2", ObjectPatch{Subtype: strPtr("quote")})
	require.NoError(t, err)
	assert.Zero(t, got.Version, "the viewer's answer carries no version")
	after := regrGet(t, driver, "pc-hl-2")
	assert.Equal(t, "quote", after.Subtype)
	assert.Equal(t, "note on pc-hl-2", after.InboxNote)
}

// The owner's conditional edit still goes through at the current
// version and is refused, naming the current version, at another.
func TestPatchObject_OwnerIfVersionKept(t *testing.T) {
	svc, driver := pcEnv(t)
	stored := regrGet(t, driver, "pc-hl-2")
	_, err := svc.PatchObject(ownerCtx(), "pc-hl-2", ObjectPatch{Subtype: strPtr("quote"), IfVersion: stored.Version + 1})
	var mismatch *VersionMismatchError
	require.ErrorAs(t, err, &mismatch)
	assert.Equal(t, stored.Version, mismatch.Current)

	got, err := svc.PatchObject(ownerCtx(), "pc-hl-2", ObjectPatch{Subtype: strPtr("quote"), IfVersion: stored.Version})
	require.NoError(t, err)
	assert.Equal(t, stored.Version+1, got.Version)
}
