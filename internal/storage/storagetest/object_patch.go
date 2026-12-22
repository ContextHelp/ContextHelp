package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ObjectPatchConformance checks the one-transaction object patch of a
// driver (ObjectStore.Patch): the object, the stance with its history
// entry and the highlight colour land together; a stale IfVersion, an
// active hold or a part that fails to write leaves every part as it
// was; unchanged parts write nothing; a missing object is refused, and
// a restricted viewer's store refuses the owner-private parts.
func ObjectPatchConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	f := &patchFixture{drv: drv, objs: drv.Objects(), ctx: context.Background(), at: fixtureTime()}
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *patchFixture)
	}{
		{"writes every part", patchWritesEveryPart},
		{"stale if version writes nothing", patchIfVersion},
		{"held object writes nothing", patchHeld},
		{"a failing part rolls back the others", patchRollsBack},
		{"unchanged parts write nothing", patchUnchanged},
		{"missing object", patchMissing},
		{"restricted viewer refused", patchRestricted},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, f) })
	}
}

type patchFixture struct {
	drv  storage.StorageDriver
	objs storage.ObjectStore
	ctx  context.Context
	at   time.Time
}

// patchType is the type of the objects the cases store.
const patchType = "obj-patch"

func (f *patchFixture) create(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	if err := f.objs.Create(f.ctx, &storage.KnowledgeObject{
		ID: id, Type: patchType, Subtype: "before", RawContent: "patched " + id, Status: storage.ObjectStatusActive,
		ContentHash: "sha256:" + id, InboxNote: "first note", CreatedAt: f.at, UpdatedAt: f.at,
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return f.load(t, id)
}

func (f *patchFixture) load(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	o, err := f.objs.Get(f.ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return o
}

// full is a patch of every part: subtype and note on the object, the
// stance agree, the colour c.
func (f *patchFixture) full(t *testing.T, id string, c storage.HighlightColor) storage.ObjectPatchWrite {
	t.Helper()
	o := f.load(t, id)
	o.Subtype, o.InboxNote, o.UpdatedAt = "after", "second note", f.at.Add(time.Hour)
	return storage.ObjectPatchWrite{
		Object:         o,
		Stance:         &storage.StanceUpdate{Next: storage.StancePtr(storage.StanceAgree), By: "prn_owner", At: f.at.Add(time.Hour)},
		HighlightColor: &storage.HighlightColorUpdate{Next: &c, At: f.at.Add(time.Hour)},
	}
}

// unchanged fails t unless object id is as before left it: the patched
// fields, the version and the stance history.
func (f *patchFixture) unchanged(t *testing.T, id string, before *storage.KnowledgeObject) {
	t.Helper()
	got := f.load(t, id)
	if got.Version != before.Version || got.Subtype != before.Subtype || got.InboxNote != before.InboxNote ||
		got.Stance != nil || got.HighlightColor != nil {
		t.Errorf("refused patch wrote: version %d subtype %q note %q stance %v colour %s",
			got.Version, got.Subtype, got.InboxNote, got.Stance, colorString(got.HighlightColor))
	}
	if h, err := f.objs.StanceHistory(f.ctx, id); err != nil || len(h) != 0 {
		t.Errorf("stance history = %v, %v; want none", h, err)
	}
}

func patchWritesEveryPart(t *testing.T, f *patchFixture) {
	f.create(t, "op-all")
	res, err := f.objs.Patch(f.ctx, "op-all", f.full(t, "op-all", storage.HighlightPink))
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !res.Written || !res.StanceChanged || !res.HighlightColorChanged {
		t.Errorf("result %+v, want every part written", res)
	}
	got := f.load(t, "op-all")
	if got.Subtype != "after" || got.InboxNote != "second note" {
		t.Errorf("object part: subtype %q note %q", got.Subtype, got.InboxNote)
	}
	if got.Stance == nil || *got.Stance != storage.StanceAgree {
		t.Errorf("stance %v, want agree", got.Stance)
	}
	if !sameColor(got.HighlightColor, hlColorPtr(storage.HighlightPink)) {
		t.Errorf("colour %s, want pink", colorString(got.HighlightColor))
	}
	if h, err := f.objs.StanceHistory(f.ctx, "op-all"); err != nil || len(h) != 1 {
		t.Errorf("stance history = %v, %v; want one entry", h, err)
	}
	if !got.UpdatedAt.Equal(f.at.Add(time.Hour)) {
		t.Errorf("updated_at %v, want %v", got.UpdatedAt, f.at.Add(time.Hour))
	}
}

func patchIfVersion(t *testing.T, f *patchFixture) {
	before := f.create(t, "op-if")
	p := f.full(t, "op-if", storage.HighlightCyan)
	p.IfVersion = before.Version + 1
	if _, err := f.objs.Patch(f.ctx, "op-if", p); !errors.Is(err, storage.ErrObjectChanged) {
		t.Fatalf("stale IfVersion = %v, want ErrObjectChanged", err)
	}
	f.unchanged(t, "op-if", before)

	p.IfVersion = before.Version
	if _, err := f.objs.Patch(f.ctx, "op-if", p); err != nil {
		t.Fatalf("current IfVersion: %v", err)
	}
}

func patchHeld(t *testing.T, f *patchFixture) {
	before := f.create(t, "op-held")
	if _, err := f.drv.Holds().Place(f.ctx, &storage.ObjectHold{ObjectID: "op-held", HoldID: "op-hold", Source: "test", PlacedBy: "prn_owner", PlacedAt: f.at}); err != nil {
		t.Fatalf("Place hold: %v", err)
	}
	for name, p := range map[string]storage.ObjectPatchWrite{
		"every part":       f.full(t, "op-held", storage.HighlightYellow),
		"stance, colour":   {Stance: f.full(t, "op-held", storage.HighlightYellow).Stance, HighlightColor: f.full(t, "op-held", storage.HighlightYellow).HighlightColor},
		"object, colour":   {Object: f.full(t, "op-held", storage.HighlightYellow).Object, HighlightColor: f.full(t, "op-held", storage.HighlightYellow).HighlightColor},
		"object part only": {Object: f.full(t, "op-held", storage.HighlightYellow).Object},
	} {
		if _, err := f.objs.Patch(f.ctx, "op-held", p); !errors.Is(err, storage.ErrObjectHeld) {
			t.Errorf("%s: Patch(held) = %v, want ErrObjectHeld", name, err)
		}
		f.unchanged(t, "op-held", before)
	}
}

// The colour is written last; one outside the column's set fails its
// write after the object and the stance were written in the same
// transaction, and neither of them stays.
func patchRollsBack(t *testing.T, f *patchFixture) {
	before := f.create(t, "op-rollback")
	if _, err := f.objs.Patch(f.ctx, "op-rollback", f.full(t, "op-rollback", storage.HighlightColor("purple"))); err == nil {
		t.Fatal("Patch with a colour outside the set succeeded")
	}
	f.unchanged(t, "op-rollback", before)
}

func patchUnchanged(t *testing.T, f *patchFixture) {
	f.create(t, "op-same")
	if _, err := f.objs.Patch(f.ctx, "op-same", f.full(t, "op-same", storage.HighlightPink)); err != nil {
		t.Fatalf("Patch: %v", err)
	}
	before := f.load(t, "op-same")
	p := f.full(t, "op-same", storage.HighlightPink)
	p.Object = nil
	res, err := f.objs.Patch(f.ctx, "op-same", p)
	if err != nil || res.Written || res.StanceChanged || res.HighlightColorChanged {
		t.Fatalf("Patch(same) = %+v, %v; want nothing written", res, err)
	}
	if got := f.load(t, "op-same"); got.Version != before.Version || !got.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("no-op wrote: version %d updated_at %v", got.Version, got.UpdatedAt)
	}
}

func patchMissing(t *testing.T, f *patchFixture) {
	c := storage.HighlightYellow
	if _, err := f.objs.Patch(f.ctx, "op-missing", storage.ObjectPatchWrite{HighlightColor: &storage.HighlightColorUpdate{Next: &c, At: f.at}}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Patch(missing) = %v, want ErrNotFound", err)
	}
}

func patchRestricted(t *testing.T, f *patchFixture) {
	before := f.create(t, "op-viewer")
	viewer := storage.ScopedDriver(viewerOfType(patchType, "prn_viewer"), f.drv).Objects()
	full := f.full(t, "op-viewer", storage.HighlightPink)
	for name, p := range map[string]storage.ObjectPatchWrite{
		"stance": {Stance: full.Stance},
		"colour": {HighlightColor: full.HighlightColor},
		"all":    full,
	} {
		if _, err := viewer.Patch(f.ctx, "op-viewer", p); !errors.Is(err, storage.ErrRestrictedViewer) {
			t.Errorf("%s: viewer Patch = %v, want ErrRestrictedViewer", name, err)
		}
		f.unchanged(t, "op-viewer", before)
	}
}
