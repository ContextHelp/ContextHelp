package storagetest

import (
	"context"
	"slices"
	"sort"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// tagKeyObjects are the objects the tag-key conformance seeds: three
// spellings of one tag, a non-ASCII one, and an untagged object.
var tagKeyObjects = []struct{ id, label string }{
	{"tk-space", "client data"},
	{"tk-hyphen", "Client-Data"},
	{"tk-under", "client_data"},
	{"tk-accent", "Écriture"},
	{"tk-none", ""},
}

// setJoiners switches tags.joiner to v and re-opens drv (Init), which
// reconciles the stored tag keys to it. The previous setting comes back,
// with keys reconciled again, when t ends.
func setJoiners(t *testing.T, drv storage.StorageDriver, v string) {
	t.Helper()
	j, err := taglabel.ParseJoiners(v)
	if err != nil {
		t.Fatal(err)
	}
	prev := taglabel.SetJoiners(j)
	if err := drv.Init(context.Background()); err != nil {
		t.Fatalf("Init under joiner %s: %v", v, err)
	}
	t.Cleanup(func() {
		taglabel.SetJoiners(prev)
		_ = drv.Init(context.Background())
	})
}

// rsqlMatch is the ids among ids the RSQL query q selects, through both
// MatchBySQL and ListBySQL, sorted. The two must agree.
func rsqlMatch(t *testing.T, drv storage.StorageDriver, q string, ids []string) []string {
	t.Helper()
	ctx := context.Background()
	d := search.DialectSQLite
	if sqlDialect(drv) == storage.SQLDialectPostgres {
		d = search.DialectPostgres
	}
	node, err := search.Parse(q)
	if err != nil {
		t.Fatalf("parse %q: %v", q, err)
	}
	sql, args, err := search.CompileUnnumbered(d, node, nil)
	if err != nil {
		t.Fatalf("compile %q: %v", q, err)
	}
	got, err := drv.Objects().MatchBySQL(ctx, ids, []storage.SQLPredicate{{SQL: sql, Args: args}})
	if err != nil {
		t.Fatalf("MatchBySQL %q: %v", q, err)
	}
	var matched []string
	for _, id := range ids {
		if m := got[id]; len(m) == 1 && m[0] {
			matched = append(matched, id)
		}
	}
	sort.Strings(matched)
	numbered, nargs, err := search.CompileFor(d, node)
	if err != nil {
		t.Fatalf("compile %q: %v", q, err)
	}
	listed, _, err := drv.Objects().ListBySQL(ctx, numbered, nargs, storage.ObjectFilter{Limit: 50})
	if err != nil {
		t.Fatalf("ListBySQL %q: %v", q, err)
	}
	var lids []string
	for _, o := range listed {
		if slices.Contains(ids, o.ID) {
			lids = append(lids, o.ID)
		}
	}
	sort.Strings(lids)
	if !slices.Equal(lids, matched) {
		t.Errorf("%q: ListBySQL %v and MatchBySQL %v disagree", q, lids, matched)
	}
	return matched
}

// TagKeyRSQLConformance pins that the query language's tag comparisons
// (==, !=, =in=) match by the stored tag key under every tags.joiner
// value: case aside, an enabled joiner equal to a space, non-ASCII case
// folded as the key folds it, and != failing closed (it excludes every
// spelling of the tag, not only the literal one).
func TagKeyRSQLConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	ids := make([]string, 0, len(tagKeyObjects))
	for _, o := range tagKeyObjects {
		obj := searchFixtureObject(o.id, "note", "tagkeyword")
		if o.label != "" {
			obj.Tags = []storage.Tag{{Label: o.label}}
		}
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("Create %s: %v", o.id, err)
		}
		ids = append(ids, o.id)
	}
	all := slices.Clone(ids)
	sort.Strings(all)
	without := func(hit []string) []string {
		var out []string
		for _, id := range all {
			if !slices.Contains(hit, id) {
				out = append(out, id)
			}
		}
		return out
	}
	// The spellings each setting puts under the key of "client-data".
	hits := map[string][]string{
		"hyphen":     {"tk-hyphen", "tk-space"},
		"-":          {"tk-hyphen", "tk-space"},
		"underscore": {"tk-hyphen"},
		"_":          {"tk-hyphen"},
		"both":       {"tk-hyphen", "tk-space", "tk-under"},
		"-_":         {"tk-hyphen", "tk-space", "tk-under"},
	}
	for _, v := range []string{"hyphen", "-", "underscore", "_", "both", "-_"} {
		t.Run("joiner="+v, func(t *testing.T) {
			setJoiners(t, drv, v)
			hit := hits[v]
			for _, c := range []struct {
				q    string
				want []string
			}{
				{"tag==client-data", hit},
				{"tag==CLIENT-DATA", hit},
				{"tag!=client-data", without(hit)},
				{"tag=in=(client-data,nope)", hit},
				{"tag==écriture", []string{"tk-accent"}},
				{"tag==ÉCRITURE", []string{"tk-accent"}},
				{"tag!=écriture", without([]string{"tk-accent"})},
				{"tag==nope", nil},
			} {
				if got := rsqlMatch(t, drv, c.q, ids); !slices.Equal(got, c.want) {
					t.Errorf("%s: %v, want %v", c.q, got, c.want)
				}
			}
		})
	}
}

// TagKeyReconcileConformance pins the reconcile: the stored tag keys are
// recomputed when tags.joiner changes (here at re-open), so queries
// follow the new setting, and re-opening again under the same setting
// changes nothing.
func TagKeyReconcileConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	setJoiners(t, drv, "hyphen")
	ids := make([]string, 0, 4)
	for _, o := range tagKeyObjects[:3] {
		obj := searchFixtureObject(o.id, "note", "reconcileword")
		obj.Tags = []storage.Tag{{Label: o.label}}
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("Create %s: %v", o.id, err)
		}
		ids = append(ids, o.id)
	}
	if got := rsqlMatch(t, drv, "tag==client_data", ids); !slices.Equal(got, []string{"tk-under"}) {
		t.Fatalf("under hyphen: tag==client_data = %v, want [tk-under]", got)
	}
	setJoiners(t, drv, "underscore")
	want := []string{"tk-space", "tk-under"}
	if got := rsqlMatch(t, drv, "tag==client_data", ids); !slices.Equal(got, want) {
		t.Errorf("after re-keying to underscore: tag==client_data = %v, want %v", got, want)
	}
	if err := drv.Init(ctx); err != nil {
		t.Fatal(err)
	}
	if got := rsqlMatch(t, drv, "tag==client_data", ids); !slices.Equal(got, want) {
		t.Errorf("re-open under the same setting: %v, want %v", got, want)
	}
	// A write after the change is keyed under the new setting.
	obj := searchFixtureObject("tk-late", "note", "reconcileword")
	obj.Tags = []storage.Tag{{Label: "client data"}}
	if err := drv.Objects().Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	if got := rsqlMatch(t, drv, "tag==client_data", append(ids, "tk-late")); !slices.Contains(got, "tk-late") {
		t.Errorf("a write under underscore is not keyed under it: %v", got)
	}
}
