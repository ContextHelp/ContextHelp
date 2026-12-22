package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// HighlightColorConformance checks the highlight colour contract of a
// driver: Create writes the colour, Get and List read it back, Update
// leaves it alone, SetHighlightColor sets, changes and clears it (a
// no-op writes nothing), bumps the version and updated_at, honours
// IfVersion, refuses a missing or held object, and a restricted viewer's
// store refuses it.
func HighlightColorConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	f := &hlColorFixture{drv: drv, objs: drv.Objects(), ctx: context.Background(), at: fixtureTime()}
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *hlColorFixture)
	}{
		{"create writes the colour", hlColorCreate},
		{"list reads the colour", hlColorList},
		{"update keeps the colour", hlColorUpdate},
		{"set changes and clears the colour", hlColorSet},
		{"unchanged colour reports no change", hlColorUnchanged},
		{"if version", hlColorIfVersion},
		{"missing object", hlColorMissing},
		{"held object", hlColorHeld},
		{"restricted viewer refused", hlColorRestricted},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, f) })
	}
}

// hlColorFixture is the driver and clock the cases share; later cases
// read objects earlier ones store.
type hlColorFixture struct {
	drv  storage.StorageDriver
	objs storage.ObjectStore
	ctx  context.Context
	at   time.Time
}

func (f *hlColorFixture) create(t *testing.T, id string, c *storage.HighlightColor) {
	t.Helper()
	if err := f.objs.Create(f.ctx, &storage.KnowledgeObject{
		ID: id, Type: hlColorType, RawContent: "highlight " + id, Status: storage.ObjectStatusActive,
		ContentHash: "sha256:" + id, HighlightColor: c, CreatedAt: f.at, UpdatedAt: f.at,
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func (f *hlColorFixture) load(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	o, err := f.objs.Get(f.ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return o
}

// hlColorType is the type of the objects the cases store.
const hlColorType = "hl-color"

func hlColorPtr(c storage.HighlightColor) *storage.HighlightColor { return &c }

func sameColor(a, b *storage.HighlightColor) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func colorString(c *storage.HighlightColor) string {
	if c == nil {
		return "<none>"
	}
	return string(*c)
}

func hlColorCreate(t *testing.T, f *hlColorFixture) {
	f.create(t, "hl-create", hlColorPtr(storage.HighlightCyan))
	if got := f.load(t, "hl-create"); !sameColor(got.HighlightColor, hlColorPtr(storage.HighlightCyan)) || got.Version != 1 {
		t.Fatalf("colour %s version %d, want cyan 1", colorString(got.HighlightColor), got.Version)
	}
	f.create(t, "hl-none", nil)
	if got := f.load(t, "hl-none"); got.HighlightColor != nil {
		t.Errorf("no colour read back as %s", colorString(got.HighlightColor))
	}
}

func hlColorList(t *testing.T, f *hlColorFixture) {
	rows, _, err := f.objs.List(f.ctx, storage.ObjectFilter{Type: hlColorType})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	got := map[string]*storage.HighlightColor{}
	for _, o := range rows {
		got[o.ID] = o.HighlightColor
	}
	if !sameColor(got["hl-create"], hlColorPtr(storage.HighlightCyan)) || got["hl-none"] != nil {
		t.Errorf("listed colors: hl-create %s, hl-none %s", colorString(got["hl-create"]), colorString(got["hl-none"]))
	}
}

func hlColorUpdate(t *testing.T, f *hlColorFixture) {
	o := f.load(t, "hl-create")
	o.HighlightColor = nil
	o.InboxNote = "edited note"
	if err := f.objs.Update(f.ctx, o); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got := f.load(t, "hl-create"); !sameColor(got.HighlightColor, hlColorPtr(storage.HighlightCyan)) {
		t.Errorf("Update changed the colour to %s", colorString(got.HighlightColor))
	}
}

func hlColorSet(t *testing.T, f *hlColorFixture) {
	f.create(t, "hl-set", nil)
	steps := []*storage.HighlightColor{hlColorPtr(storage.HighlightYellow), hlColorPtr(storage.HighlightPink), nil}
	for i, next := range steps {
		at := f.at.Add(time.Duration(i+1) * time.Minute)
		changed, err := f.objs.SetHighlightColor(f.ctx, "hl-set", storage.HighlightColorUpdate{Next: next, At: at})
		if err != nil || !changed {
			t.Fatalf("SetHighlightColor %d = %v, %v; want true, nil", i, changed, err)
		}
		got := f.load(t, "hl-set")
		if !sameColor(got.HighlightColor, next) {
			t.Errorf("step %d: colour %s, want %s", i, colorString(got.HighlightColor), colorString(next))
		}
		if got.Version != int64(i+2) {
			t.Errorf("step %d: version %d, want %d", i, got.Version, i+2)
		}
		if !got.UpdatedAt.Equal(at) {
			t.Errorf("step %d: updated_at %v, want %v", i, got.UpdatedAt, at)
		}
	}
}

func hlColorUnchanged(t *testing.T, f *hlColorFixture) {
	f.create(t, "hl-same", hlColorPtr(storage.HighlightPink))
	changed, err := f.objs.SetHighlightColor(f.ctx, "hl-same", storage.HighlightColorUpdate{Next: hlColorPtr(storage.HighlightPink), At: f.at.Add(time.Hour)})
	if err != nil || changed {
		t.Fatalf("SetHighlightColor(same) = %v, %v; want false, nil", changed, err)
	}
	if got := f.load(t, "hl-same"); got.Version != 1 || !got.UpdatedAt.Equal(f.at) {
		t.Errorf("no-op wrote: version %d updated_at %v", got.Version, got.UpdatedAt)
	}
}

func hlColorIfVersion(t *testing.T, f *hlColorFixture) {
	f.create(t, "hl-if", nil)
	_, err := f.objs.SetHighlightColor(f.ctx, "hl-if", storage.HighlightColorUpdate{Next: hlColorPtr(storage.HighlightYellow), At: f.at, IfVersion: 2})
	if !errors.Is(err, storage.ErrObjectChanged) {
		t.Fatalf("stale IfVersion = %v, want ErrObjectChanged", err)
	}
	if got := f.load(t, "hl-if"); got.HighlightColor != nil || got.Version != 1 {
		t.Fatalf("refused write landed: colour %s version %d", colorString(got.HighlightColor), got.Version)
	}
	if _, err := f.objs.SetHighlightColor(f.ctx, "hl-if", storage.HighlightColorUpdate{Next: hlColorPtr(storage.HighlightYellow), At: f.at, IfVersion: 1}); err != nil {
		t.Fatalf("current IfVersion: %v", err)
	}
}

func hlColorMissing(t *testing.T, f *hlColorFixture) {
	_, err := f.objs.SetHighlightColor(f.ctx, "hl-missing", storage.HighlightColorUpdate{Next: hlColorPtr(storage.HighlightYellow), At: f.at})
	if !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("SetHighlightColor(missing) = %v, want ErrNotFound", err)
	}
}

func hlColorHeld(t *testing.T, f *hlColorFixture) {
	f.create(t, "hl-held", nil)
	if _, err := f.drv.Holds().Place(f.ctx, &storage.ObjectHold{ObjectID: "hl-held", HoldID: "hl-hold", Source: "test", PlacedBy: "prn_owner", PlacedAt: f.at}); err != nil {
		t.Fatalf("Place hold: %v", err)
	}
	_, err := f.objs.SetHighlightColor(f.ctx, "hl-held", storage.HighlightColorUpdate{Next: hlColorPtr(storage.HighlightYellow), At: f.at})
	if !errors.Is(err, storage.ErrObjectHeld) {
		t.Fatalf("SetHighlightColor(held) = %v, want ErrObjectHeld", err)
	}
	if got := f.load(t, "hl-held"); got.HighlightColor != nil {
		t.Errorf("held object got colour %s", colorString(got.HighlightColor))
	}
}

func hlColorRestricted(t *testing.T, f *hlColorFixture) {
	viewer := storage.ScopedDriver(viewerOfType(hlColorType, "prn_viewer"), f.drv).Objects()
	if _, err := viewer.SetHighlightColor(f.ctx, "hl-none", storage.HighlightColorUpdate{Next: hlColorPtr(storage.HighlightPink), At: f.at}); !errors.Is(err, storage.ErrRestrictedViewer) {
		t.Errorf("viewer SetHighlightColor = %v, want ErrRestrictedViewer", err)
	}
	if got := f.load(t, "hl-none"); got.HighlightColor != nil {
		t.Errorf("viewer's refused write landed: %s", colorString(got.HighlightColor))
	}
}
