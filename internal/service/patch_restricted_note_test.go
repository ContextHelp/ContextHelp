package service

import (
	"context"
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
