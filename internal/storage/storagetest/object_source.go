package storagetest

import (
	"context"
	"sort"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ObjectSourceFilterConformance pins ObjectFilter.Source: an exact match
// on the source column among many rows (no prefix or substring match,
// LIKE wildcards literal), combined with Type and Status.
func ObjectSourceFilterConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	seed := []struct{ id, typ, source, status string }{
		{"src-0", "entity_page", "entity_page:ctxt://entity/a/b", "active"},
		{"src-1", "entity_page", "entity_page:ctxt://entity/a/bc", "active"},
		{"src-2", "entity_page", "entity_page:ctxt://entity/a", "active"},
		{"src-3", "entity_page", "entity_page:ctxt://entity/a_b", "active"},
		{"src-4", "entity_page", "entity_page:ctxt://entity/a%", "active"},
		{"src-5", "note", "entity_page:ctxt://entity/a/b", "active"},
		{"src-6", "entity_page", "entity_page:ctxt://entity/a/b", "discarded"},
		{"src-7", "note", "", "active"},
	}
	for _, r := range seed {
		obj := searchFixtureObject(r.id, r.typ, "source filter")
		obj.Source, obj.Status = r.source, r.status
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("Create %s: %v", r.id, err)
		}
	}
	cases := []struct {
		name   string
		filter storage.ObjectFilter
		want   []string
	}{
		{"exact", storage.ObjectFilter{Source: "entity_page:ctxt://entity/a/b"}, []string{"src-0", "src-5"}},
		{"with type", storage.ObjectFilter{Type: "entity_page", Source: "entity_page:ctxt://entity/a/b"}, []string{"src-0"}},
		{"status all", storage.ObjectFilter{Type: "entity_page", Source: "entity_page:ctxt://entity/a/b", Status: storage.ObjectStatusAll}, []string{"src-0", "src-6"}},
		{"no prefix match", storage.ObjectFilter{Source: "entity_page:ctxt://entity/a"}, []string{"src-2"}},
		{"underscore literal", storage.ObjectFilter{Source: "entity_page:ctxt://entity/a_b"}, []string{"src-3"}},
		{"percent literal", storage.ObjectFilter{Source: "entity_page:ctxt://entity/a%"}, []string{"src-4"}},
		{"no match", storage.ObjectFilter{Source: "entity_page:zzz"}, nil},
		{"type only", storage.ObjectFilter{Type: "note"}, []string{"src-5", "src-7"}},
	}
	for _, c := range cases {
		got, _, err := drv.Objects().List(ctx, c.filter)
		if err != nil {
			t.Fatalf("%s: List: %v", c.name, err)
		}
		ids := make([]string, 0, len(got))
		for _, o := range got {
			ids = append(ids, o.ID)
		}
		sort.Strings(ids)
		if len(ids) != len(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, ids, c.want)
			continue
		}
		for i := range ids {
			if ids[i] != c.want[i] {
				t.Errorf("%s: got %v, want %v", c.name, ids, c.want)
				break
			}
		}
	}
}
