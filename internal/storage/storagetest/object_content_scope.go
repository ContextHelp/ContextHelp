package storagetest

import (
	"context"
	"sort"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ObjectContentScopeConformance pins the three filters content generation
// scopes by: IDs (an explicit set), SessionID (one session) and
// SourceMatch (a source or source-key prefix, or a metadata source type),
// with LIKE wildcards literal and the other filters still ANDed.
func ObjectContentScopeConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	seed := []struct {
		id, source, key, session, sourceType string
	}{
		{"cs-0", "/notes/research/a.md", "watch:/notes/research/a.md", "sess-1", ""},
		{"cs-1", "/notes/research/b.md", "watch:/notes/research/b.md", "sess-1", ""},
		{"cs-2", "/notes/other/c.md", "watch:/notes/other/c.md", "sess-2", ""},
		{"cs-3", "/notes/res_arch/d.md", "", "", ""},
		{"cs-4", "https://example.test/x", "feed:alpha/1", "", "rss"},
		{"cs-5", "/notes/res%/e.md", "", "", ""},
	}
	for _, r := range seed {
		obj := searchFixtureObject(r.id, "note", "content scope")
		obj.Source, obj.SourceKey, obj.SessionID = r.source, r.key, r.session
		if r.sourceType != "" {
			obj.Metadata = map[string]any{"source_type": r.sourceType}
		}
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("Create %s: %v", r.id, err)
		}
	}
	cases := []struct {
		name   string
		filter storage.ObjectFilter
		want   []string
	}{
		{"ids", storage.ObjectFilter{IDs: []string{"cs-0", "cs-4", "missing"}}, []string{"cs-0", "cs-4"}},
		{"ids and session", storage.ObjectFilter{IDs: []string{"cs-0", "cs-2"}, SessionID: "sess-1"}, []string{"cs-0"}},
		{"session", storage.ObjectFilter{SessionID: "sess-1"}, []string{"cs-0", "cs-1"}},
		{"session no match", storage.ObjectFilter{SessionID: "sess-9"}, nil},
		{"source path prefix", storage.ObjectFilter{SourceMatch: "/notes/research/"}, []string{"cs-0", "cs-1"}},
		{"source key prefix", storage.ObjectFilter{SourceMatch: "feed:alpha"}, []string{"cs-4"}},
		{"adapter source type", storage.ObjectFilter{SourceMatch: "rss"}, []string{"cs-4"}},
		{"underscore literal", storage.ObjectFilter{SourceMatch: "/notes/res_"}, []string{"cs-3"}},
		{"percent literal", storage.ObjectFilter{SourceMatch: "/notes/res%"}, []string{"cs-5"}},
		{"prefix and session", storage.ObjectFilter{SourceMatch: "/notes/", SessionID: "sess-2"}, []string{"cs-2"}},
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
