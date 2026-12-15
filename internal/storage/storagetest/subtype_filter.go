package storagetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SubtypeFilterConformance pins the contract the lateral candidate list
// reads through: an object's Subtype is stored by Create and rewritten by
// Update, an ObjectFilter with a Subtype keeps exactly the objects of that
// subtype (and Type), and with SortCreatedID and AfterKey the filtered list
// is walked in pages, ties on created_at broken by ID, a candidate that
// changed subtype between pages dropping out of the walk.
func SubtypeFilterConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	objs := drv.Objects()
	now := fixtureTime()
	for _, c := range []struct {
		id, typ, sub string
		at           time.Time
	}{
		{"sf-c", "lateral_candidate", "probationary", now},
		{"sf-a", "lateral_candidate", "probationary", now},
		{"sf-b", "lateral_candidate", "promoted", now},
		{"sf-d", "lateral_candidate", "probationary", now.Add(time.Minute)},
		{"sf-0", "lateral_candidate", "probationary", now.Add(-time.Minute)},
		{"sf-other", "text", "probationary", now},
	} {
		if err := objs.Create(ctx, &storage.KnowledgeObject{
			ID: c.id, Type: c.typ, Subtype: c.sub, RawContent: c.id, ContentHash: "sha256:" + c.id,
			Status: storage.ObjectStatusActive, CreatedAt: c.at, UpdatedAt: c.at,
		}); err != nil {
			t.Fatalf("Create %s: %v", c.id, err)
		}
	}
	walk := func(sub string) []string {
		t.Helper()
		var got []string
		var after *storage.ObjectPosition
		for range 10 {
			rows, _, err := objs.List(ctx, storage.ObjectFilter{
				Type: "lateral_candidate", Subtype: sub, Sort: storage.SortCreatedID, Dir: "asc", AfterKey: after, Limit: 2,
			})
			if err != nil {
				t.Fatalf("List subtype %q: %v", sub, err)
			}
			if len(rows) == 0 {
				return got
			}
			for _, o := range rows {
				got = append(got, o.ID)
			}
			last := rows[len(rows)-1]
			after = &storage.ObjectPosition{CreatedAt: last.CreatedAt, ID: last.ID}
		}
		t.Fatalf("List subtype %q: the keyset walk does not end", sub)
		return nil
	}
	sameIDs(t, "probationary walk", walk("probationary"), []string{"sf-0", "sf-a", "sf-c", "sf-d"})
	sameIDs(t, "promoted walk", walk("promoted"), []string{"sf-b"})
	sameIDs(t, "any subtype", walk(""), []string{"sf-0", "sf-a", "sf-b", "sf-c", "sf-d"})

	// Update rewrites the subtype: the object moves between the lists.
	c, err := objs.Get(ctx, "sf-c")
	if err != nil {
		t.Fatalf("Get sf-c: %v", err)
	}
	c.Subtype = "promoted"
	if err := objs.Update(ctx, c); err != nil {
		t.Fatalf("Update sf-c: %v", err)
	}
	sameIDs(t, "probationary after update", walk("probationary"), []string{"sf-0", "sf-a", "sf-d"})
	sameIDs(t, "promoted after update", walk("promoted"), []string{"sf-b", "sf-c"})
}

func sameIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
}
