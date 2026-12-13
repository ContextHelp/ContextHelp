package storagetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// StanceConformance checks the stance contract of a driver: Create
// writes the stance and version 1, Update leaves the stance alone and
// bumps the version, SetStance changes the stance with one history entry
// per change (none for a no-op), honours IfVersion, and the history goes
// with the object.
func StanceConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	at := fixtureTime()
	agree, neutral := storage.StanceAgree, storage.StanceNeutral

	create := func(t *testing.T, id string, s *storage.Stance) {
		t.Helper()
		if err := objs.Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "stance " + id, Status: "active",
			ContentHash: "sha256:" + id, Stance: s, CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	load := func(t *testing.T, id string) *storage.KnowledgeObject {
		t.Helper()
		o, err := objs.Get(ctx, id)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		return o
	}
	history := func(t *testing.T, id string) []storage.StanceChange {
		t.Helper()
		h, err := objs.StanceHistory(ctx, id)
		if err != nil {
			t.Fatalf("StanceHistory: %v", err)
		}
		return h
	}

	t.Run("create writes stance and version 1", func(t *testing.T) {
		create(t, "st-create", &agree)
		got := load(t, "st-create")
		if !storage.SameStance(got.Stance, &agree) || got.Version != 1 {
			t.Fatalf("stance %v version %d, want agree 1", got.Stance, got.Version)
		}
		create(t, "st-none", nil)
		if got := load(t, "st-none"); got.Stance != nil {
			t.Errorf("no stance read back as %q", *got.Stance)
		}
		if h := history(t, "st-create"); len(h) != 0 {
			t.Errorf("create recorded history %+v", h)
		}
	})

	t.Run("update keeps the stance and bumps the version", func(t *testing.T) {
		o := load(t, "st-create")
		o.Stance = nil
		o.RawContent = "edited"
		if err := objs.Update(ctx, o); err != nil {
			t.Fatalf("Update: %v", err)
		}
		got := load(t, "st-create")
		if !storage.SameStance(got.Stance, &agree) {
			t.Errorf("Update changed the stance to %v", got.Stance)
		}
		if got.Version != o.Version+1 {
			t.Errorf("version %d after update of %d", got.Version, o.Version)
		}
	})

	t.Run("set stance appends history once per change", func(t *testing.T) {
		create(t, "st-set", nil)
		steps := []*storage.Stance{&agree, &agree, &neutral, nil}
		for i, next := range steps {
			if _, err := objs.SetStance(ctx, "st-set", storage.StanceUpdate{Next: next, By: "prn_a", At: at.Add(time.Duration(i+1) * time.Minute)}); err != nil {
				t.Fatalf("SetStance %d: %v", i, err)
			}
		}
		got := load(t, "st-set")
		if got.Stance != nil {
			t.Errorf("stance %q after clear", *got.Stance)
		}
		// Three changes (the repeated agree is none): version 1 + 3.
		if got.Version != 4 {
			t.Errorf("version %d, want 4", got.Version)
		}
		if !got.UpdatedAt.Equal(at.Add(4 * time.Minute)) {
			t.Errorf("updated_at %v, want the last change's time", got.UpdatedAt)
		}
		h := history(t, "st-set")
		want := []struct{ prev, next *storage.Stance }{{nil, &agree}, {&agree, &neutral}, {&neutral, nil}}
		if len(h) != len(want) {
			t.Fatalf("history %+v, want %d entries", h, len(want))
		}
		for i, w := range want {
			if !storage.SameStance(h[i].Previous, w.prev) || !storage.SameStance(h[i].Next, w.next) || h[i].Principal != "prn_a" {
				t.Errorf("entry %d = %+v, want %v -> %v by prn_a", i, h[i], w.prev, w.next)
			}
		}
		if !h[0].ChangedAt.Equal(at.Add(time.Minute)) {
			t.Errorf("first change at %v", h[0].ChangedAt)
		}
	})

	t.Run("unchanged stance reports no change", func(t *testing.T) {
		create(t, "st-same", &neutral)
		changed, err := objs.SetStance(ctx, "st-same", storage.StanceUpdate{Next: &neutral, At: at})
		if err != nil || changed {
			t.Fatalf("SetStance(same) = %v, %v; want false, nil", changed, err)
		}
		if got := load(t, "st-same"); got.Version != 1 {
			t.Errorf("no-op bumped version to %d", got.Version)
		}
	})

	t.Run("if version", func(t *testing.T) {
		create(t, "st-if", nil)
		if _, err := objs.SetStance(ctx, "st-if", storage.StanceUpdate{Next: &agree, At: at, IfVersion: 2}); !errors.Is(err, storage.ErrObjectChanged) {
			t.Fatalf("stale IfVersion = %v, want ErrObjectChanged", err)
		}
		if got := load(t, "st-if"); got.Stance != nil || len(history(t, "st-if")) != 0 {
			t.Fatalf("refused write landed: %v", got.Stance)
		}
		if _, err := objs.SetStance(ctx, "st-if", storage.StanceUpdate{Next: &agree, At: at, IfVersion: 1}); err != nil {
			t.Fatalf("current IfVersion: %v", err)
		}
	})

	t.Run("missing object", func(t *testing.T) {
		if _, err := objs.SetStance(ctx, "st-missing", storage.StanceUpdate{Next: &agree, At: at}); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("SetStance(missing) = %v, want ErrNotFound", err)
		}
	})

	t.Run("job carries its stance", func(t *testing.T) {
		job := &storage.Job{ID: "st-job", Type: "ingest:text", Status: storage.JobPending, Payload: "x",
			UserStance: storage.StanceLeanDisagree, CreatedAt: at, UpdatedAt: at}
		if err := drv.Jobs().Create(ctx, job); err != nil {
			t.Fatalf("create job: %v", err)
		}
		got, err := drv.Jobs().Get(ctx, "st-job")
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		if got.UserStance != storage.StanceLeanDisagree {
			t.Errorf("job stance %q", got.UserStance)
		}
	})

	t.Run("history deleted with the object", func(t *testing.T) {
		create(t, "st-del", nil)
		if _, err := objs.SetStance(ctx, "st-del", storage.StanceUpdate{Next: &agree, At: at}); err != nil {
			t.Fatalf("SetStance: %v", err)
		}
		if err := objs.Delete(ctx, "st-del"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if h := history(t, "st-del"); len(h) != 0 {
			t.Errorf("history outlived the object: %+v", h)
		}
	})
}
