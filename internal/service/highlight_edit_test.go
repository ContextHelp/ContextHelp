package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func hlColor(c storage.HighlightColor) storage.OptionalHighlightColor {
	return storage.OptionalHighlightColor{Set: true, Value: &c}
}

// pcViewerCtx is pcEnv's restricted viewer: its grant shows every field
// of a note, so it sees pc-hl-1 and pc-hl-2.
func pcViewerCtx(t *testing.T, driver storage.StorageDriver) context.Context {
	t.Helper()
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), pcViewer, "", time.Now())
	require.NoError(t, err)
	return sharing.WithViewer(context.Background(), v)
}

// The owner sets a highlight's note, then clears it with an empty one;
// each edit bumps the version and leaves the other fields alone.
func TestPatchObject_NoteSetsAndClears(t *testing.T) {
	svc, driver := pcEnv(t)
	before := regrGet(t, driver, "pc-hl-1")

	got, err := svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{Note: strPtr("a sharper note")})
	require.NoError(t, err)
	assert.Equal(t, "a sharper note", got.InboxNote)
	assert.Equal(t, before.Version+1, got.Version)
	assert.Equal(t, before.Stance, got.Stance, "the stance is not the note")

	got, err = svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{Note: strPtr(""), IfVersion: got.Version})
	require.NoError(t, err)
	assert.Empty(t, got.InboxNote)
	stored := regrGet(t, driver, "pc-hl-1")
	assert.Empty(t, stored.InboxNote)
	_, anchored := storage.AnchorOf(stored.Metadata)
	assert.True(t, anchored, "the anchor stays")
}

// The owner sets, changes and clears (null) a highlight's colour; each
// change bumps the version, an unchanged colour writes nothing.
func TestPatchObject_HighlightColorSetsChangesClears(t *testing.T) {
	svc, driver := pcEnv(t)
	v0 := regrGet(t, driver, "pc-hl-1").Version

	got, err := svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: hlColor(storage.HighlightPink)})
	require.NoError(t, err)
	require.NotNil(t, got.HighlightColor)
	assert.Equal(t, storage.HighlightPink, *got.HighlightColor)
	assert.Equal(t, v0+1, got.Version)

	got, err = svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: hlColor(storage.HighlightPink)})
	require.NoError(t, err)
	assert.Equal(t, v0+1, got.Version, "an unchanged colour writes nothing")

	got, err = svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: hlColor(storage.HighlightCyan), IfVersion: v0 + 1})
	require.NoError(t, err)
	assert.Equal(t, storage.HighlightCyan, *got.HighlightColor)

	got, err = svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: storage.OptionalHighlightColor{Set: true}})
	require.NoError(t, err)
	assert.Nil(t, got.HighlightColor)
	assert.Nil(t, regrGet(t, driver, "pc-hl-1").HighlightColor)
}

// A colour is a highlight's: an object without an anchor is refused one
// and nothing is written; clearing it there is a no-op.
func TestPatchObject_HighlightColorNeedsAnchor(t *testing.T) {
	svc, driver := pcEnv(t)
	before := regrGet(t, driver, "pc-plain")
	_, err := svc.PatchObject(ownerCtx(), "pc-plain", ObjectPatch{Title: strPtr("retitled"), HighlightColor: hlColor(storage.HighlightYellow)})
	require.ErrorIs(t, err, ErrInvalidPatch)
	assert.Contains(t, err.Error(), "highlight")
	after := regrGet(t, driver, "pc-plain")
	assert.Equal(t, before.Version, after.Version, "a refused patch wrote")
	assert.Nil(t, after.HighlightColor)
	assert.Equal(t, before.Summaries, after.Summaries)

	_, err = svc.PatchObject(ownerCtx(), "pc-plain", ObjectPatch{HighlightColor: storage.OptionalHighlightColor{Set: true}})
	require.NoError(t, err)
	assert.Equal(t, before.Version, regrGet(t, driver, "pc-plain").Version)
}

// The note and the colour are the owner's: a restricted caller setting
// or clearing either is refused with ErrOwnerOnlyField before anything
// is written, even alongside a field it may edit, even on a highlight
// its grant shows in full.
func TestPatchObject_NoteAndColorRestrictedRefused(t *testing.T) {
	svc, driver := pcEnv(t)
	_, err := svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: hlColor(storage.HighlightYellow)})
	require.NoError(t, err)
	before := regrGet(t, driver, "pc-hl-1")
	ctx := pcViewerCtx(t, driver)

	for name, p := range map[string]ObjectPatch{
		"note":            {Note: strPtr("viewer's note")},
		"clear note":      {Note: strPtr("")},
		"colour":          {HighlightColor: hlColor(storage.HighlightPink)},
		"clear colour":    {HighlightColor: storage.OptionalHighlightColor{Set: true}},
		"title and note":  {Title: strPtr("viewer's title"), Note: strPtr("viewer's note")},
		"tags and colour": {Tags: &[]string{"viewer"}, HighlightColor: hlColor(storage.HighlightPink)},
		"unchanged note":  {Note: strPtr("note on pc-hl-1")},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.PatchObject(ctx, "pc-hl-1", p)
			require.ErrorIs(t, err, ErrOwnerOnlyField)
			after := regrGet(t, driver, "pc-hl-1")
			assert.Equal(t, before.Version, after.Version, "a refused patch wrote")
			assert.Equal(t, "note on pc-hl-1", after.InboxNote)
			assert.Equal(t, before.HighlightColor, after.HighlightColor)
			assert.Equal(t, before.Summaries, after.Summaries)
			assert.Equal(t, before.Tags, after.Tags)
		})
	}
}

// A restricted caller's edit of a field it may change keeps the owner's
// note and colour as they are, and what it reads back carries neither.
func TestPatchObject_RestrictedEditKeepsOwnerFields(t *testing.T) {
	svc, driver := pcEnv(t)
	_, err := svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: hlColor(storage.HighlightCyan)})
	require.NoError(t, err)

	got, err := svc.PatchObject(pcViewerCtx(t, driver), "pc-hl-1", ObjectPatch{Tags: &[]string{"shared"}})
	require.NoError(t, err)
	assert.Empty(t, got.InboxNote, "the viewer's answer has no note")
	assert.Nil(t, got.HighlightColor, "the viewer's answer has no colour")
	b, err := json.Marshal(got)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "highlight_color")
	assert.NotContains(t, string(b), "note on pc-hl-1")

	stored := regrGet(t, driver, "pc-hl-1")
	assert.Equal(t, "note on pc-hl-1", stored.InboxNote)
	require.NotNil(t, stored.HighlightColor)
	assert.Equal(t, storage.HighlightCyan, *stored.HighlightColor)
	require.Len(t, stored.Tags, 1)
	assert.Equal(t, "shared", stored.Tags[0].Label)
}

// An encrypted object's note is sealed with its content: a plain-text
// note is never written next to it.
func TestPatchObject_NoteOnEncryptedRefused(t *testing.T) {
	svc, driver := pcEnv(t)
	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "pc-sealed", Type: "note", RawContent: "sealed body", ContentHash: "sha256:pc-sealed",
		Status: storage.ObjectStatusActive, Encrypted: true, InboxNote: "sealed note",
		CreatedAt: regrNow, UpdatedAt: regrNow,
	}))
	_, err := svc.PatchObject(ownerCtx(), "pc-sealed", ObjectPatch{Note: strPtr("plain note")})
	require.ErrorIs(t, err, ErrInvalidPatch)
	assert.Contains(t, err.Error(), "encrypted")
	after := regrGet(t, driver, "pc-sealed")
	assert.Equal(t, "sealed note", after.InboxNote)
	assert.Equal(t, int64(1), after.Version)
}

// A stale If-Match refuses a note or colour edit and writes nothing; at
// the current version one patch sets note, colour and stance together.
func TestPatchObject_NoteColorIfVersion(t *testing.T) {
	for name, p := range map[string]ObjectPatch{
		"note":   {Note: strPtr("late")},
		"colour": {HighlightColor: hlColor(storage.HighlightPink)},
		"both":   {Note: strPtr("late"), HighlightColor: hlColor(storage.HighlightPink)},
	} {
		t.Run(name, func(t *testing.T) {
			svc, driver := pcEnv(t)
			cur := regrGet(t, driver, "pc-hl-2")
			p.IfVersion = cur.Version + 3
			_, err := svc.PatchObject(ownerCtx(), "pc-hl-2", p)
			var vm *VersionMismatchError
			require.True(t, errors.As(err, &vm), "err = %v", err)
			assert.Equal(t, cur.Version, vm.Current)
			after := regrGet(t, driver, "pc-hl-2")
			assert.Equal(t, cur.Version, after.Version)
			assert.Equal(t, "note on pc-hl-2", after.InboxNote)
			assert.Nil(t, after.HighlightColor)
		})
	}

	svc, driver := pcEnv(t)
	cur := regrGet(t, driver, "pc-hl-2")
	got, err := svc.PatchObject(ownerCtx(), "pc-hl-2", ObjectPatch{
		Note: strPtr("all at once"), HighlightColor: hlColor(storage.HighlightYellow),
		Stance:    storage.OptionalStance{Set: true, Value: stancePtr(storage.StanceAgree)},
		IfVersion: cur.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, "all at once", got.InboxNote)
	assert.Equal(t, storage.HighlightYellow, *got.HighlightColor)
	assert.Equal(t, storage.StanceAgree, *got.Stance)
	assert.Equal(t, cur.Version+3, got.Version, "three writes")
}

// The owner's highlight rows carry the colour; a restricted viewer's
// carry no colour key.
func TestPageHighlights_Color(t *testing.T) {
	svc, driver := pcEnv(t)
	_, err := svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{HighlightColor: hlColor(storage.HighlightPink)})
	require.NoError(t, err)

	hs, _, err := svc.pageHighlights(ownerCtx(), pcPage, "", MaxPageHighlights)
	require.NoError(t, err)
	require.Equal(t, "pc-hl-1", hs[0].ObjectID)
	require.NotNil(t, hs[0].HighlightColor)
	assert.Equal(t, storage.HighlightPink, *hs[0].HighlightColor)
	assert.Nil(t, hs[1].HighlightColor)

	res, err := svc.PageHighlights(pcViewerCtx(t, driver), pcPage, "")
	require.NoError(t, err)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "highlight_color")
	assert.NotContains(t, string(b), "pink")
}

// A hold refuses the whole patch: with metadata, the stance and the
// colour all sent to a held highlight, nothing of it is written.
func TestPatchObject_HeldObjectRefusesWholePatch(t *testing.T) {
	svc, driver := pcEnv(t)
	_, err := driver.Holds().Place(ownerCtx(), &storage.ObjectHold{
		ObjectID: "pc-hl-1", HoldID: "h-hl", Source: "legal", Reason: "litigation", PlacedBy: "legal", PlacedAt: time.Now(),
	})
	require.NoError(t, err)
	before := regrGet(t, driver, "pc-hl-1")

	for name, p := range map[string]ObjectPatch{
		"all":            {Subtype: strPtr("quote"), Note: strPtr("late"), Stance: storage.OptionalStance{Set: true, Value: storage.StancePtr(storage.StanceAgree)}, HighlightColor: hlColor(storage.HighlightCyan)},
		"stance, colour": {Stance: storage.OptionalStance{Set: true, Value: storage.StancePtr(storage.StanceAgree)}, HighlightColor: hlColor(storage.HighlightCyan)},
		"colour":         {HighlightColor: hlColor(storage.HighlightCyan)},
	} {
		_, err := svc.PatchObject(ownerCtx(), "pc-hl-1", p)
		require.ErrorIs(t, err, storage.ErrObjectHeld, name)
		after := regrGet(t, driver, "pc-hl-1")
		assert.Equal(t, before.Version, after.Version, name)
		assert.Equal(t, before.Subtype, after.Subtype, name)
		assert.Equal(t, before.InboxNote, after.InboxNote, name)
		assert.Equal(t, before.Stance, after.Stance, name)
		assert.Equal(t, before.HighlightColor, after.HighlightColor, name)
	}
}

// holdMidPatchDriver places a hold on an object while a patch of it is
// being written: once the first of a patch's separate writes has landed,
// or, for a patch written in one transaction, which has no point between
// its writes, just before that transaction reads the hold. writes
// records each object write the patch made.
type holdMidPatchDriver struct {
	storage.StorageDriver
	placed *bool
	writes *[]string
}

func (d holdMidPatchDriver) Objects() storage.ObjectStore {
	return holdMidPatchObjects{ObjectStore: d.StorageDriver.Objects(), d: d}
}

type holdMidPatchObjects struct {
	storage.ObjectStore
	d holdMidPatchDriver
}

func (o holdMidPatchObjects) hold(ctx context.Context, id, write string) error {
	*o.d.writes = append(*o.d.writes, write)
	if *o.d.placed {
		return nil
	}
	*o.d.placed = true
	_, err := o.d.Holds().Place(ctx, &storage.ObjectHold{
		ObjectID: id, HoldID: "h-mid", Source: "legal", Reason: "litigation", PlacedBy: "legal", PlacedAt: time.Now(),
	})
	return err
}

func (o holdMidPatchObjects) Update(ctx context.Context, obj *storage.KnowledgeObject) error {
	if err := o.ObjectStore.Update(ctx, obj); err != nil {
		return err
	}
	return o.hold(ctx, obj.ID, "Update")
}

func (o holdMidPatchObjects) UpdateUnchanged(ctx context.Context, obj *storage.KnowledgeObject, changeSeq int64) error {
	if err := o.ObjectStore.UpdateUnchanged(ctx, obj, changeSeq); err != nil {
		return err
	}
	return o.hold(ctx, obj.ID, "UpdateUnchanged")
}

func (o holdMidPatchObjects) SetStance(ctx context.Context, id string, u storage.StanceUpdate) (bool, error) {
	changed, err := o.ObjectStore.SetStance(ctx, id, u)
	if err != nil {
		return changed, err
	}
	return changed, o.hold(ctx, id, "SetStance")
}

func (o holdMidPatchObjects) SetHighlightColor(ctx context.Context, id string, u storage.HighlightColorUpdate) (bool, error) {
	changed, err := o.ObjectStore.SetHighlightColor(ctx, id, u)
	if err != nil {
		return changed, err
	}
	return changed, o.hold(ctx, id, "SetHighlightColor")
}

func (o holdMidPatchObjects) Patch(ctx context.Context, id string, p storage.ObjectPatchWrite) (storage.ObjectPatchResult, error) {
	if err := o.hold(ctx, id, "Patch"); err != nil {
		return storage.ObjectPatchResult{}, err
	}
	return o.ObjectStore.Patch(ctx, id, p)
}

// A hold placed while a patch is being written refuses all of it: the
// metadata, the note, the stance and the colour stay as they were, and
// the caller gets the hold error.
func TestPatchObject_HoldMidPatchWritesNothing(t *testing.T) {
	for name, p := range map[string]ObjectPatch{
		"metadata, note, stance, colour": {Subtype: strPtr("quote"), Note: strPtr("late"), Stance: storage.OptionalStance{Set: true, Value: storage.StancePtr(storage.StanceAgree)}, HighlightColor: hlColor(storage.HighlightCyan)},
		"stance, colour":                 {Stance: storage.OptionalStance{Set: true, Value: storage.StancePtr(storage.StanceAgree)}, HighlightColor: hlColor(storage.HighlightCyan)},
		"note, colour":                   {Note: strPtr("late"), HighlightColor: hlColor(storage.HighlightCyan)},
	} {
		t.Run(name, func(t *testing.T) {
			svc, driver := pcEnv(t)
			before := regrGet(t, driver, "pc-hl-1")
			placed, writes := false, []string{}
			svc.store = holdMidPatchDriver{StorageDriver: driver, placed: &placed, writes: &writes}

			_, err := svc.PatchObject(ownerCtx(), "pc-hl-1", p)
			require.ErrorIs(t, err, storage.ErrObjectHeld)
			require.True(t, placed, "the hold was not placed")
			after := regrGet(t, driver, "pc-hl-1")
			assert.Equal(t, before.Version, after.Version)
			assert.Equal(t, before.Subtype, after.Subtype)
			assert.Equal(t, before.InboxNote, after.InboxNote)
			assert.Equal(t, before.Stance, after.Stance)
			assert.Equal(t, before.HighlightColor, after.HighlightColor)
		})
	}
}

// A patch of every kind of field reaches the store as one write, the
// transaction the hold and the version are checked in.
func TestPatchObject_OneStoreWrite(t *testing.T) {
	svc, driver := pcEnv(t)
	cur := regrGet(t, driver, "pc-hl-1")
	placed, writes := true, []string{} // no hold
	svc.store = holdMidPatchDriver{StorageDriver: driver, placed: &placed, writes: &writes}

	got, err := svc.PatchObject(ownerCtx(), "pc-hl-1", ObjectPatch{
		Subtype: strPtr("quote"), Note: strPtr("one write"), HighlightColor: hlColor(storage.HighlightPink),
		Stance:    storage.OptionalStance{Set: true, Value: storage.StancePtr(storage.StanceAgree)},
		IfVersion: cur.Version,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Patch"}, writes)
	assert.Equal(t, "quote", got.Subtype)
	assert.Equal(t, "one write", got.InboxNote)
	assert.Equal(t, storage.HighlightPink, *got.HighlightColor)
	assert.Equal(t, storage.StanceAgree, *got.Stance)
}
