package storagetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	slugGermany = "place/germany"
	slugWinner  = "m/winner"
	slugLoser   = "m/loser"
)

// wantResolve checks Resolve(mention) answers slug.
func wantResolve(t *testing.T, es storage.EntityStore, mention, slug string) {
	t.Helper()
	if e, err := es.Resolve(context.Background(), mention); err != nil || e.Slug != slug {
		t.Errorf("Resolve(%q) = %v, %v; want %s", mention, e, err, slug)
	}
}

// wantResolveNothing checks Resolve(mention) is not found.
func wantResolveNothing(t *testing.T, es storage.EntityStore, mention string) {
	t.Helper()
	if e, err := es.Resolve(context.Background(), mention); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Resolve(%q) = %v, %v; want ErrNotFound", mention, e, err)
	}
}

// wantLabels checks the non-und labels of slug.
func wantLabels(t *testing.T, es storage.EntityStore, slug string, want ...string) {
	t.Helper()
	got, err := es.Labels(context.Background(), slug)
	if err != nil {
		t.Fatalf("Labels(%s): %v", slug, err)
	}
	if !slices.Equal(labelStrings(got), want) {
		t.Errorf("Labels(%s) = %v, want %v", slug, labelStrings(got), want)
	}
}

// wantMergedInto checks the redirect of slug ("" for none).
func wantMergedInto(t *testing.T, es storage.EntityStore, slug, into string) {
	t.Helper()
	e, err := es.Get(context.Background(), slug)
	if err != nil || e.MergedInto != into {
		t.Errorf("Get(%s) = %+v, %v; want merged into %q", slug, e, err, into)
	}
}

// labelEntity upserts a full entity of namespace ns.
func labelEntity(t *testing.T, drv storage.StorageDriver, slug, title, ns string, aliases []string, created time.Time, registry string) *storage.Entity {
	t.Helper()
	e := &storage.Entity{
		Slug: slug, Title: title, Namespace: ns, Aliases: aliases,
		RegistryURL: registry, CreatedAt: created, UpdatedAt: created,
	}
	if err := drv.Entities().Upsert(context.Background(), e); err != nil {
		t.Fatalf("Upsert %s: %v", slug, err)
	}
	return e
}

func labelOf(t *testing.T, slug, lang, label, kind, source string) storage.EntityLabel {
	t.Helper()
	l, ok := storage.NewEntityLabel(slug, lang, label, kind, source, fixtureTime())
	if !ok {
		t.Fatalf("NewEntityLabel(%q, %q) is not a label", slug, label)
	}
	return l
}

// labelStrings lists the labels as owner|lang|label, sorted, without
// the und labels an entity record gets from its title, aliases and
// slug: a test names the labels it adds.
func labelStrings(ls []storage.EntityLabel) []string {
	out := make([]string, 0, len(ls))
	for _, l := range ls {
		if l.Lang == storage.LabelLangUndetermined {
			continue
		}
		out = append(out, l.EntitySlug+"|"+l.Lang+"|"+l.Label)
	}
	slices.Sort(out)
	return out
}

// EntityLabelConformance pins the label and merge contract every driver
// must honour (ADR-087 section 2): labels are stored once, matched by
// their folded key in any language, shown on the canonical entity after
// a merge, and a merge is a reversible redirect that never crosses a
// namespace and never moves a slug or an edge.
func EntityLabelConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	t.Run("labels are stored once and matched by folded key", func(t *testing.T) { labelsMatchByNorm(t, drv) })
	t.Run("merge is a redirect", func(t *testing.T) { mergeRedirects(t, drv) })
	t.Run("merge refusals", func(t *testing.T) { mergeRefusals(t, drv) })
	t.Run("unmerge restores", func(t *testing.T) { unmergeRestores(t, drv) })
	t.Run("backfill labels existing entities", func(t *testing.T) { backfillLabels(t, drv) })
	t.Run("label visible only if its source object is", func(t *testing.T) { labelScope(t, drv) })
}

func labelsMatchByNorm(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	now := fixtureTime()
	labelEntity(t, drv, slugGermany, "Germany", "place", nil, now, "")
	labelEntity(t, drv, "place/montreal", "Montreal", "place", nil, now, "")
	labelEntity(t, drv, "org/orange", "Orange", "org", nil, now, "")
	labelEntity(t, drv, "concept/orange", "Orange", "concept", nil, now, "")

	in := []storage.EntityLabel{
		labelOf(t, slugGermany, "en", "Germany", storage.LabelKindPref, "src-1"),
		labelOf(t, slugGermany, "fr", "Allemagne", storage.LabelKindPref, "src-2"),
		labelOf(t, "place/montreal", "fr", "Montréal", storage.LabelKindPref, "src-3"),
		labelOf(t, "org/orange", "fr", "Orange", storage.LabelKindPref, "src-4"),
		labelOf(t, "concept/orange", "fr", "orange", storage.LabelKindPref, "src-5"),
	}
	n, err := es.AddLabels(ctx, in)
	if err != nil || n != len(in) {
		t.Fatalf("AddLabels = %d, %v; want %d", n, err, len(in))
	}
	if n, err = es.AddLabels(ctx, in); err != nil || n != 0 {
		t.Fatalf("AddLabels again = %d, %v; want 0 (a label is stored once)", n, err)
	}
	wantLabels(t, es, slugGermany, slugGermany+"|en|Germany", slugGermany+"|fr|Allemagne")
	got, _ := es.Labels(ctx, slugGermany)
	for _, l := range got {
		if l.Canonical != slugGermany || l.Namespace != "place" || l.Norm == "" || l.ID == "" {
			t.Errorf("label %+v: want canonical, namespace, norm and id set", l)
		}
	}

	// The folded key matches across case and accents, in any language.
	for _, q := range []string{"allemagne", "ALLEMAGNE", "  Allemagne  ", slugGermany} {
		wantResolve(t, es, q, slugGermany)
	}
	// Title and label fold alike.
	wantResolve(t, es, "Montreal", "place/montreal")
	// Two entities carry the key: ambiguous, so no answer.
	wantResolveNothing(t, es, "orange")

	byNorm, err := es.ListLabels(ctx, storage.LabelFilter{Namespace: "org"})
	if err != nil || len(labelStrings(byNorm)) != 1 || byNorm[0].EntitySlug != "org/orange" {
		t.Fatalf("ListLabels(org) = %v, %v; want the one org label", labelStrings(byNorm), err)
	}
	// Namespace and key together: the filters apply in either order.
	both, err := es.ListLabels(ctx, storage.LabelFilter{Namespace: "place", Norm: "allemagne"})
	if err != nil || len(both) != 1 || both[0].EntitySlug != slugGermany {
		t.Fatalf("ListLabels(place, allemagne) = %v, %v; want the one label of germany", labelStrings(both), err)
	}
	if none, _ := es.ListLabels(ctx, storage.LabelFilter{Namespace: "org", Norm: "allemagne"}); len(none) != 0 {
		t.Errorf("ListLabels(org, allemagne) = %v, want none", labelStrings(none))
	}
	if _, err := es.Labels(ctx, "nowhere/nothing"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Labels(unknown) err = %v, want ErrNotFound", err)
	}
	if _, err := es.AddLabels(ctx, []storage.EntityLabel{labelOf(t, "ghost/none", "en", "Ghost", "", "")}); err == nil {
		t.Error("AddLabels for an owner with no row must fail")
	}
}

func mergeRedirects(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	early, late := fixtureTime(), fixtureTime().Add(time.Hour)
	labelEntity(t, drv, slugWinner, "Winner", "m", []string{"The Winner"}, early, "")
	labelEntity(t, drv, slugLoser, "Perdant", "m", []string{"Le Perdant"}, late, "")
	if _, err := es.AddLabels(ctx, []storage.EntityLabel{
		labelOf(t, slugWinner, "en", "Winner", storage.LabelKindPref, ""),
		labelOf(t, slugLoser, "fr", "Perdant", storage.LabelKindPref, ""),
	}); err != nil {
		t.Fatal(err)
	}
	edge := &storage.Edge{
		ID: "merge-edge", FromType: "object", FromID: "merge-object",
		ToType: storage.EdgeEndpointEntity, ToID: "ctxt://entity/m/loser",
		EdgeType: "mentions", Weight: 1, CreatedAt: early,
	}
	if err := drv.Edges().Create(ctx, edge); err != nil {
		t.Fatalf("seed edge: %v", err)
	}

	if err := es.Merge(ctx, slugLoser, slugWinner, storage.MergeFold); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	wantMergedInto(t, es, slugLoser, slugWinner)
	if loser, _ := es.Get(ctx, slugLoser); loser.MergeMethod != string(storage.MergeFold) || loser.Slug != slugLoser || loser.Title != "Perdant" {
		t.Errorf("loser row changed: %+v", loser)
	}
	// Readers canonicalise: the loser's slug and its names answer with the winner.
	for _, q := range []string{slugLoser, "Perdant", "le perdant"} {
		wantResolve(t, es, q, slugWinner)
	}
	wantLabels(t, es, slugWinner, slugLoser+"|fr|Perdant", slugWinner+"|en|Winner")
	got, _ := es.Labels(ctx, slugWinner)
	for _, l := range got {
		if l.Canonical != slugWinner {
			t.Errorf("label %+v: canonical = %q, want the winner", l, l.Canonical)
		}
	}
	w, _ := es.Get(ctx, slugWinner)
	for _, a := range []string{"The Winner", "Perdant", "Le Perdant"} {
		if !slices.Contains(w.Aliases, a) {
			t.Errorf("winner aliases %v lack %q", w.Aliases, a)
		}
	}
	wantMergedInto(t, es, slugWinner, "")
	mergeKeepsRows(t, drv, late)
}

// mergeKeepsRows checks a merge touches no edge, hides the redirect row
// only from a canonical listing, and survives an upsert of the row.
func mergeKeepsRows(t *testing.T, drv storage.StorageDriver, late time.Time) {
	ctx := context.Background()
	es := drv.Entities()
	edges, err := drv.Edges().ListTo(ctx, storage.EdgeEndpointEntity, "ctxt://entity/"+slugLoser)
	if err != nil || len(edges) != 1 {
		t.Errorf("edges to the loser = %v, %v; want the one edge, untouched", edges, err)
	}
	list, err := es.List(ctx, storage.EntityFilter{Namespace: "m", CanonicalOnly: true})
	if err != nil || len(list) != 1 || list[0].Slug != slugWinner {
		t.Errorf("List(canonical) = %v, %v; want only the winner", list, err)
	}
	if all, _ := es.List(ctx, storage.EntityFilter{Namespace: "m"}); len(all) != 2 {
		t.Errorf("List(all) = %d rows, want 2: the redirect row stays", len(all))
	}
	labelEntity(t, drv, slugLoser, "Perdant", "m", nil, late, "")
	wantMergedInto(t, es, slugLoser, slugWinner)
}

func mergeRefusals(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	now := fixtureTime()
	labelEntity(t, drv, "r/a", "A", "r", nil, now, "")
	labelEntity(t, drv, "r/b", "B", "r", nil, now, "")
	labelEntity(t, drv, "r/c", "C", "r", nil, now, "")
	labelEntity(t, drv, "other/a", "A", "other", nil, now, "")
	if err := es.Merge(ctx, "r/a", "r/b", storage.MergeManual); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name          string
		loser, winner string
		method        storage.MergeMethod
		want          error
	}{
		{"cross-namespace is a hard gate", "other/a", "r/b", storage.MergeExact, storage.ErrCrossNamespace},
		{"self", "r/c", "r/c", storage.MergeManual, storage.ErrMergeSame},
		{"unknown winner", "r/c", "r/nothing", storage.MergeManual, storage.ErrNotFound},
		{"unknown loser", "r/nothing", "r/b", storage.MergeManual, storage.ErrNotFound},
		{"into a merged entity", "r/c", "r/a", storage.MergeManual, storage.ErrMergeWinner},
		{"of a merged entity", "r/a", "r/c", storage.MergeManual, storage.ErrMergeLoser},
		{"unknown method", "r/c", "r/b", storage.MergeMethod("guess"), storage.ErrMergeRefused},
	} {
		if err := es.Merge(ctx, c.loser, c.winner, c.method); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	// A refused merge leaves no pointer.
	wantMergedInto(t, es, "other/a", "")
	wantMergedInto(t, es, "r/c", "")
	for _, e := range []error{storage.ErrCrossNamespace, storage.ErrMergeSame, storage.ErrMergeWinner, storage.ErrMergeLoser} {
		if !errors.Is(e, storage.ErrMergeRefused) {
			t.Errorf("%v does not wrap ErrMergeRefused", e)
		}
	}
}

func unmergeRestores(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	now := fixtureTime()
	labelEntity(t, drv, "u/a", "Alpha", "u", nil, now, "")
	labelEntity(t, drv, "u/b", "Beta", "u", []string{"Bee"}, now.Add(time.Hour), "")
	labelEntity(t, drv, "u/c", "Gamma", "u", nil, now.Add(2*time.Hour), "")
	if _, err := es.AddLabels(ctx, []storage.EntityLabel{
		labelOf(t, "u/a", "en", "Alpha", "", ""),
		labelOf(t, "u/b", "fr", "Bêta", "", ""),
		labelOf(t, "u/c", "en", "Gamma", "", ""),
	}); err != nil {
		t.Fatal(err)
	}
	if err := es.Unmerge(ctx, "u/a"); !errors.Is(err, storage.ErrNotMerged) {
		t.Errorf("Unmerge of a canonical entity err = %v, want ErrNotMerged", err)
	}
	if err := es.Unmerge(ctx, "u/nothing"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Unmerge unknown err = %v, want ErrNotFound", err)
	}

	// c into b, then b into a: c is compressed to point at a.
	if err := es.Merge(ctx, "u/c", "u/b", storage.MergeExact); err != nil {
		t.Fatal(err)
	}
	if err := es.Merge(ctx, "u/b", "u/a", storage.MergeManual); err != nil {
		t.Fatal(err)
	}
	wantMergedInto(t, es, "u/c", "u/a") // compressed, one hop
	wantLabels(t, es, "u/a", "u/a|en|Alpha", "u/b|fr|Bêta", "u/c|en|Gamma")
	a, _ := es.Get(ctx, "u/a")
	for _, name := range []string{"Beta", "Bee", "Gamma"} {
		if !slices.Contains(a.Aliases, name) {
			t.Errorf("a aliases %v lack %q", a.Aliases, name)
		}
	}

	// Unmerge b: b leaves a and takes c back; a loses b's and c's names.
	if err := es.Unmerge(ctx, "u/b"); err != nil {
		t.Fatalf("Unmerge: %v", err)
	}
	wantMergedInto(t, es, "u/b", "")
	wantMergedInto(t, es, "u/c", "u/b")
	wantLabels(t, es, "u/a", "u/a|en|Alpha")
	wantLabels(t, es, "u/b", "u/b|fr|Bêta", "u/c|en|Gamma")
	if a, _ = es.Get(ctx, "u/a"); len(a.Aliases) != 0 {
		t.Errorf("a aliases after unmerge = %v, want none", a.Aliases)
	}
	wantResolve(t, es, "Bêta", "u/b")
	// The split is remembered on both, so a later mention does not join them again.
	for _, pair := range [][2]string{{"u/a", "u/b"}, {"u/b", "u/a"}} {
		e, _ := es.Get(ctx, pair[0])
		if !slices.Contains(storage.DistinctFrom(e), pair[1]) {
			t.Errorf("%s distinct_from = %v, want %s", pair[0], storage.DistinctFrom(e), pair[1])
		}
	}
	// And the last redirect.
	if err := es.Unmerge(ctx, "u/c"); err != nil {
		t.Fatal(err)
	}
	wantMergedInto(t, es, "u/c", "")
}

func backfillLabels(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	now := fixtureTime()
	e := labelEntity(t, drv, "bf/ecole-polytechnique", "École Polytechnique", "bf", []string{"UdeM", "ecole polytechnique"}, now, "")
	// A write of the record labels it: title, aliases and slug, in und.
	got, err := es.Labels(ctx, e.Slug)
	if err != nil {
		t.Fatal(err)
	}
	// Title, UdeM; the second alias and the slug title fold to the title's key.
	norms := map[string]bool{}
	var pref []string
	for _, l := range got {
		norms[l.Norm] = true
		if l.Lang != storage.LabelLangUndetermined || l.SourceObjectID != "" {
			t.Errorf("record label %+v: want und, no source object", l)
		}
		if l.Kind == storage.LabelKindPref {
			pref = append(pref, l.Label)
		}
	}
	if !norms["ecole polytechnique"] || !norms["udem"] || len(norms) != 2 {
		t.Errorf("record keys = %v, want the title's and udem", norms)
	}
	if !slices.Equal(pref, []string{"École Polytechnique"}) {
		t.Errorf("pref labels = %v, want the title only", pref)
	}
	// Repeating the backfill stores nothing and changes nothing.
	if n, err := es.BackfillLabels(ctx); err != nil || n != 0 {
		t.Errorf("BackfillLabels = %d, %v; want 0 for entities already labelled", n, err)
	}
	if after, _ := es.Get(ctx, e.Slug); after.Title != e.Title || !slices.Equal(after.Aliases, e.Aliases) || after.Slug != e.Slug {
		t.Errorf("backfill changed the entity: %+v", after)
	}
	refineUndLabel(t, es, e.Slug)
}

// refineUndLabel checks a record label in a known language replaces the
// und one of the same key, keeping its pref kind, and an und label yields
// to a label already carried in any language.
func refineUndLabel(t *testing.T, es storage.EntityStore, slug string) {
	ctx := context.Background()
	if _, err := es.AddLabels(ctx, []storage.EntityLabel{labelOf(t, slug, "fr", "École Polytechnique", storage.LabelKindAlt, "")}); err != nil {
		t.Fatal(err)
	}
	got, _ := es.Labels(ctx, slug)
	for _, l := range got {
		if l.Norm == "ecole polytechnique" && (l.Lang != "fr" || l.Kind != storage.LabelKindPref) {
			t.Errorf("refined label %+v: want fr, still pref", l)
		}
	}
	if n, _ := es.AddLabels(ctx, []storage.EntityLabel{labelOf(t, slug, "und", "ecole polytechnique", storage.LabelKindAlt, "")}); n != 0 {
		t.Errorf("an und label for a key already labelled was stored (%d)", n)
	}
}

func labelScope(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	now := fixtureTime()
	for _, o := range []*storage.KnowledgeObject{
		{ID: "ls-note", Type: "note", Status: storage.ObjectStatusActive, RawContent: "note", ContentHash: "sha256:ls-note", CreatedAt: now, UpdatedAt: now},
		{ID: "ls-doc", Type: "doc", Status: storage.ObjectStatusActive, RawContent: "doc", ContentHash: "sha256:ls-doc", CreatedAt: now, UpdatedAt: now},
	} {
		if err := drv.Objects().Create(ctx, o); err != nil {
			t.Fatalf("seed %s: %v", o.ID, err)
		}
	}
	// A registry entity every viewer with entities sees; its labels come
	// from two objects, one the viewer cannot read, and from the record.
	labelEntity(t, drv, "ls/thing", "Thing", "ls", []string{"Chose"}, now, "https://registry.example")
	if _, err := drv.Entities().AddLabels(ctx, []storage.EntityLabel{
		labelOf(t, "ls/thing", "en", "Thing", storage.LabelKindPref, ""),
		labelOf(t, "ls/thing", "fr", "Truc", storage.LabelKindAlt, "ls-note"),
		labelOf(t, "ls/thing", "de", "Ding", storage.LabelKindAlt, "ls-doc"),
	}); err != nil {
		t.Fatal(err)
	}
	// "Ding" is also an alias of the record: AddLabels synced it from the
	// hidden object.
	if e, _ := drv.Entities().Get(ctx, "ls/thing"); !slices.Contains(e.Aliases, "Ding") {
		t.Fatalf("aliases %v: want the label of the hidden object synced in", e.Aliases)
	}

	viewer := storage.ScopedDriver(viewerOfType("note", "prn_note"), drv)
	// A label of a hidden object stays hidden.
	want := []string{"ls/thing|en|Thing", "ls/thing|fr|Truc"}
	wantLabels(t, viewer.Entities(), "ls/thing", want...)
	all, err := viewer.Entities().ListLabels(ctx, storage.LabelFilter{Namespace: "ls"})
	if err != nil || !slices.Equal(labelStrings(all), want) {
		t.Errorf("scoped ListLabels = %v, %v, want %v", labelStrings(all), err, want)
	}
	// A hidden label resolves nothing; a visible one does.
	wantResolveNothing(t, viewer.Entities(), "Ding")
	wantResolve(t, viewer.Entities(), "Truc", "ls/thing")
	// The alias synced from the hidden object does not leak through the record.
	seen, err := viewer.Entities().Get(ctx, "ls/thing")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(seen.Aliases, "Ding") || !slices.Contains(seen.Aliases, "Chose") {
		t.Errorf("scoped aliases = %v, want Chose kept and Ding hidden", seen.Aliases)
	}
	// The owner sees all three; a viewer that sees neither object sees
	// only the record's own label.
	wantLabels(t, drv.Entities(), "ls/thing", "ls/thing|de|Ding", "ls/thing|en|Thing", "ls/thing|fr|Truc")
	wantLabels(t, storage.ScopedDriver(viewerNothing, drv).Entities(), "ls/thing", "ls/thing|en|Thing")
}
