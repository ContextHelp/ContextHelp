package storagetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// StanceConformance checks the stance contract of a driver: Create
// writes the stance and version 1, Update leaves the stance alone and
// bumps the version, SetStance changes the stance with one history entry
// per change (none for a no-op), honours IfVersion, and the history goes
// with the object. StanceCounts counts the matching objects per stance
// and Sort "stance" orders by it, agree first, objects without one
// last; a restricted viewer's store refuses both.
func StanceConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	f := &stanceFixture{drv: drv, objs: drv.Objects(), ctx: context.Background(), at: fixtureTime()}
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *stanceFixture)
	}{
		{"create writes stance and version 1", stanceCreate},
		{"update keeps the stance and bumps the version", stanceUpdate},
		{"set stance appends history once per change", stanceSetHistory},
		{"unchanged stance reports no change", stanceUnchanged},
		{"if version", stanceIfVersion},
		{"missing object", stanceMissing},
		{"job carries its stance", stanceJob},
		{"history deleted with the object", stanceDeleteHistory},
		{"stance counts group the matching objects", stanceCounts},
		{"sort by stance", stanceSort},
		{"restricted viewer neither counts nor sorts by stance", stanceRestricted},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, f) })
	}
}

// stanceFixture is the driver and clock StanceConformance's cases share;
// the cases run in order and later ones read objects earlier ones store.
type stanceFixture struct {
	drv  storage.StorageDriver
	objs storage.ObjectStore
	ctx  context.Context
	at   time.Time
}

func (f *stanceFixture) create(t *testing.T, id string, s *storage.Stance) {
	t.Helper()
	if err := f.objs.Create(f.ctx, &storage.KnowledgeObject{
		ID: id, Type: "note", RawContent: "stance " + id, Status: "active",
		ContentHash: "sha256:" + id, Stance: s, CreatedAt: f.at, UpdatedAt: f.at,
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func (f *stanceFixture) load(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	o, err := f.objs.Get(f.ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return o
}

func (f *stanceFixture) history(t *testing.T, id string) []storage.StanceChange {
	t.Helper()
	h, err := f.objs.StanceHistory(f.ctx, id)
	if err != nil {
		t.Fatalf("StanceHistory: %v", err)
	}
	return h
}

// stanceCreate checks Create writes the stance and version 1, no history.
func stanceCreate(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	f.create(t, "st-create", &agree)
	got := f.load(t, "st-create")
	if !storage.SameStance(got.Stance, &agree) || got.Version != 1 {
		t.Fatalf("stance %v version %d, want agree 1", got.Stance, got.Version)
	}
	f.create(t, "st-none", nil)
	if got := f.load(t, "st-none"); got.Stance != nil {
		t.Errorf("no stance read back as %q", *got.Stance)
	}
	if h := f.history(t, "st-create"); len(h) != 0 {
		t.Errorf("create recorded history %+v", h)
	}
}

// stanceUpdate checks Update leaves the stance alone and bumps the version.
func stanceUpdate(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	o := f.load(t, "st-create")
	o.Stance = nil
	o.RawContent = "stance edited"
	if err := f.objs.Update(f.ctx, o); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got := f.load(t, "st-create")
	if !storage.SameStance(got.Stance, &agree) {
		t.Errorf("Update changed the stance to %v", got.Stance)
	}
	if got.Version != o.Version+1 {
		t.Errorf("version %d after update of %d", got.Version, o.Version)
	}
}

// stanceSetHistory checks SetStance appends one history entry per change.
func stanceSetHistory(t *testing.T, f *stanceFixture) {
	agree, neutral := storage.StanceAgree, storage.StanceNeutral
	f.create(t, "st-set", nil)
	steps := []*storage.Stance{&agree, &agree, &neutral, nil}
	for i, next := range steps {
		if _, err := f.objs.SetStance(f.ctx, "st-set", storage.StanceUpdate{Next: next, By: "prn_a", At: f.at.Add(time.Duration(i+1) * time.Minute)}); err != nil {
			t.Fatalf("SetStance %d: %v", i, err)
		}
	}
	got := f.load(t, "st-set")
	if got.Stance != nil {
		t.Errorf("stance %q after clear", *got.Stance)
	}
	// Three changes (the repeated agree is none): version 1 + 3.
	if got.Version != 4 {
		t.Errorf("version %d, want 4", got.Version)
	}
	if !got.UpdatedAt.Equal(f.at.Add(4 * time.Minute)) {
		t.Errorf("updated_at %v, want the last change's time", got.UpdatedAt)
	}
	h := f.history(t, "st-set")
	want := []struct{ prev, next *storage.Stance }{{nil, &agree}, {&agree, &neutral}, {&neutral, nil}}
	if len(h) != len(want) {
		t.Fatalf("history %+v, want %d entries", h, len(want))
	}
	for i, w := range want {
		if !storage.SameStance(h[i].Previous, w.prev) || !storage.SameStance(h[i].Next, w.next) || h[i].Principal != "prn_a" {
			t.Errorf("entry %d = %+v, want %v -> %v by prn_a", i, h[i], w.prev, w.next)
		}
	}
	if !h[0].ChangedAt.Equal(f.at.Add(time.Minute)) {
		t.Errorf("first change at %v", h[0].ChangedAt)
	}
}

// stanceUnchanged checks setting the same stance reports no change.
func stanceUnchanged(t *testing.T, f *stanceFixture) {
	neutral := storage.StanceNeutral
	f.create(t, "st-same", &neutral)
	changed, err := f.objs.SetStance(f.ctx, "st-same", storage.StanceUpdate{Next: &neutral, At: f.at})
	if err != nil || changed {
		t.Fatalf("SetStance(same) = %v, %v; want false, nil", changed, err)
	}
	if got := f.load(t, "st-same"); got.Version != 1 {
		t.Errorf("no-op bumped version to %d", got.Version)
	}
}

// stanceIfVersion checks a stale IfVersion is refused and writes nothing.
func stanceIfVersion(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	f.create(t, "st-if", nil)
	if _, err := f.objs.SetStance(f.ctx, "st-if", storage.StanceUpdate{Next: &agree, At: f.at, IfVersion: 2}); !errors.Is(err, storage.ErrObjectChanged) {
		t.Fatalf("stale IfVersion = %v, want ErrObjectChanged", err)
	}
	if got := f.load(t, "st-if"); got.Stance != nil || len(f.history(t, "st-if")) != 0 {
		t.Fatalf("refused write landed: %v", got.Stance)
	}
	if _, err := f.objs.SetStance(f.ctx, "st-if", storage.StanceUpdate{Next: &agree, At: f.at, IfVersion: 1}); err != nil {
		t.Fatalf("current IfVersion: %v", err)
	}
}

// stanceMissing checks SetStance on a missing object is ErrNotFound.
func stanceMissing(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	if _, err := f.objs.SetStance(f.ctx, "st-missing", storage.StanceUpdate{Next: &agree, At: f.at}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("SetStance(missing) = %v, want ErrNotFound", err)
	}
}

// stanceJob checks a job round-trips its stance.
func stanceJob(t *testing.T, f *stanceFixture) {
	job := &storage.Job{ID: "st-job", Type: "ingest:text", Status: storage.JobPending, Payload: "x",
		UserStance: storage.StanceLeanDisagree, CreatedAt: f.at, UpdatedAt: f.at}
	if err := f.drv.Jobs().Create(f.ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	got, err := f.drv.Jobs().Get(f.ctx, "st-job")
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.UserStance != storage.StanceLeanDisagree {
		t.Errorf("job stance %q", got.UserStance)
	}
}

// stanceDeleteHistory checks the history goes with the object.
func stanceDeleteHistory(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	f.create(t, "st-del", nil)
	if _, err := f.objs.SetStance(f.ctx, "st-del", storage.StanceUpdate{Next: &agree, At: f.at}); err != nil {
		t.Fatalf("SetStance: %v", err)
	}
	if err := f.objs.Delete(f.ctx, "st-del"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if h := f.history(t, "st-del"); len(h) != 0 {
		t.Errorf("history outlived the object: %+v", h)
	}
}

// stanceCounts checks StanceCounts groups the matching objects.
func stanceCounts(t *testing.T, f *stanceFixture) {
	seedStanceRanks(t, f.drv, f.at)
	got, err := f.objs.StanceCounts(f.ctx, storage.ObjectFilter{Type: stanceRankType})
	if err != nil {
		t.Fatalf("StanceCounts: %v", err)
	}
	want := map[storage.Stance]int{storage.StanceAgree: 2, storage.StanceNeutral: 1, storage.StanceDisagree: 1}
	if len(got) != len(want) {
		t.Fatalf("counts %v, want %v", got, want)
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("counts[%s] = %d, want %d (all %v)", k, got[k], n, got)
		}
	}
	inbox, err := f.objs.StanceCounts(f.ctx, storage.ObjectFilter{Type: stanceRankType, Status: "inbox"})
	if err != nil {
		t.Fatalf("StanceCounts(inbox): %v", err)
	}
	if len(inbox) != 1 || inbox[storage.StanceLeanDisagree] != 1 {
		t.Errorf("inbox counts %v, want lean-disagree 1", inbox)
	}
}

// stanceSort checks Sort "stance": agree first, equal stances newest first, none last.
func stanceSort(t *testing.T, f *stanceFixture) {
	ids := func(t *testing.T, dir string) []string {
		t.Helper()
		list, _, err := f.objs.List(f.ctx, storage.ObjectFilter{Type: stanceRankType, Sort: "stance", Dir: dir})
		if err != nil {
			t.Fatalf("List(sort stance %s): %v", dir, err)
		}
		out := make([]string, len(list))
		for i, o := range list {
			out[i] = o.ID
		}
		return out
	}
	// Equal stances newest first; no stance last either way.
	if got, want := ids(t, ""), []string{"rank-agree-new", "rank-agree-old", "rank-neutral", "rank-disagree", "rank-none"}; !slices.Equal(got, want) {
		t.Errorf("asc order %v, want %v", got, want)
	}
	if got, want := ids(t, "desc"), []string{"rank-disagree", "rank-neutral", "rank-agree-new", "rank-agree-old", "rank-none"}; !slices.Equal(got, want) {
		t.Errorf("desc order %v, want %v", got, want)
	}
}

// stanceRestricted checks a restricted viewer neither counts nor sorts by stance.
func stanceRestricted(t *testing.T, f *stanceFixture) {
	viewer := storage.ScopedDriver(viewerOfType(stanceRankType, "prn_viewer"), f.drv).Objects()
	if got, err := viewer.StanceCounts(f.ctx, storage.ObjectFilter{Type: stanceRankType}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer StanceCounts = %v, %v; want ErrRestrictedViewer", got, err)
	}
	if got, _, err := viewer.List(f.ctx, storage.ObjectFilter{Type: stanceRankType, Sort: "stance"}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer List(sort stance) = %d rows, %v; want ErrRestrictedViewer", len(got), err)
	}
	if got, _, err := viewer.ListBySQL(f.ctx, "1 = 1", nil, storage.ObjectFilter{Sort: "stance"}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer ListBySQL(sort stance) = %d rows, %v; want ErrRestrictedViewer", len(got), err)
	}
	if _, _, err := viewer.List(f.ctx, storage.ObjectFilter{Type: stanceRankType}); err != nil {
		t.Errorf("viewer List: %v", err)
	}
}

// stanceRankType is the type of the objects seedStanceRanks stores.
const stanceRankType = "stance-rank"

// seedStanceRanks stores active objects of stanceRankType with agree
// (twice, an hour apart), neutral, disagree and no stance, and an inbox
// one with lean-disagree.
func seedStanceRanks(t *testing.T, drv storage.StorageDriver, at time.Time) {
	t.Helper()
	agree, neutral, disagree, lean := storage.StanceAgree, storage.StanceNeutral, storage.StanceDisagree, storage.StanceLeanDisagree
	rows := []struct {
		id     string
		stance *storage.Stance
		status string
		age    time.Duration
	}{
		{"rank-agree-old", &agree, storage.ObjectStatusActive, 2 * time.Hour},
		{"rank-agree-new", &agree, storage.ObjectStatusActive, time.Hour},
		{"rank-neutral", &neutral, storage.ObjectStatusActive, 3 * time.Hour},
		{"rank-disagree", &disagree, storage.ObjectStatusActive, 4 * time.Hour},
		{"rank-none", nil, storage.ObjectStatusActive, 0},
		{"rank-inbox", &lean, "inbox", 5 * time.Hour},
	}
	for _, r := range rows {
		created := at.Add(-r.age)
		if err := drv.Objects().Create(context.Background(), &storage.KnowledgeObject{
			ID: r.id, Type: stanceRankType, RawContent: "rank " + r.id, Status: r.status,
			ContentHash: "sha256:" + r.id, Stance: r.stance, CreatedAt: created, UpdatedAt: created,
		}); err != nil {
			t.Fatalf("seed %s: %v", r.id, err)
		}
	}
}
