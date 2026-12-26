package storagetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ThinEntityConformance pins the thin-entity round trip every driver must
// honour: a row stored by UpsertThin (registry thin sync, mentions) reads
// back through Get, List and Resolve with empty metadata, and a later full
// Upsert over it replaces it. A thin row whose stored metadata is not a JSON
// object fails every entity read, so any search graph that mentions it fails.
func ThinEntityConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	entities := drv.Entities()

	thin := &storage.Entity{
		Slug:        "thin.mentioned",
		Title:       "Mentioned",
		Namespace:   "thin",
		Aliases:     []string{"thin-alias"},
		VersionHash: "v1",
		RegistryURL: "https://registry.example/thin",
		CreatedAt:   fixtureTime(),
		UpdatedAt:   fixtureTime(),
	}
	if err := entities.UpsertThin(ctx, thin); err != nil {
		t.Fatalf("UpsertThin: %v", err)
	}

	t.Run("Get", func(t *testing.T) {
		got, err := entities.Get(ctx, thin.Slug)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		assertThinEntity(t, got)
	})

	t.Run("List", func(t *testing.T) {
		got, err := entities.List(ctx, storage.EntityFilter{ContentStatus: storage.ContentStatusThin})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(got) != 1 {
			t.Fatalf("List(thin) returned %d entities, want 1", len(got))
		}
		assertThinEntity(t, got[0])
	})

	t.Run("ResolveByAlias", func(t *testing.T) {
		got, err := entities.Resolve(ctx, "thin-alias")
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		assertThinEntity(t, got)
	})

	t.Run("FullUpsertOverThin", func(t *testing.T) {
		full := *thin
		full.Description = "Now pulled in full"
		full.Metadata = map[string]any{"source": "pull"}
		full.ContentStatus = storage.ContentStatusFull
		if err := entities.Upsert(ctx, &full); err != nil {
			t.Fatalf("Upsert over thin: %v", err)
		}
		got, err := entities.Get(ctx, thin.Slug)
		if err != nil {
			t.Fatalf("Get after full Upsert: %v", err)
		}
		if got.ContentStatus != storage.ContentStatusFull {
			t.Errorf("ContentStatus = %q, want %q", got.ContentStatus, storage.ContentStatusFull)
		}
		if got.Description != full.Description {
			t.Errorf("Description = %q, want %q", got.Description, full.Description)
		}
		if got.Metadata["source"] != "pull" || len(got.Metadata) != 1 {
			t.Errorf("Metadata = %v, want map[source:pull]", got.Metadata)
		}

		// A thin re-sync never clobbers the full record.
		if err := entities.UpsertThin(ctx, thin); err != nil {
			t.Fatalf("UpsertThin over full: %v", err)
		}
		got, err = entities.Get(ctx, thin.Slug)
		if err != nil {
			t.Fatalf("Get after thin re-sync: %v", err)
		}
		if got.ContentStatus != storage.ContentStatusFull || got.Metadata["source"] != "pull" {
			t.Errorf("thin re-sync clobbered full record: status=%q metadata=%v", got.ContentStatus, got.Metadata)
		}
	})
}

func assertThinEntity(t *testing.T, got *storage.Entity) {
	t.Helper()
	if got.Slug != "thin.mentioned" || got.Title != "Mentioned" || got.Namespace != "thin" {
		t.Errorf("entity = %s/%q/%s, want thin.mentioned/\"Mentioned\"/thin", got.Slug, got.Title, got.Namespace)
	}
	if got.ContentStatus != storage.ContentStatusThin {
		t.Errorf("ContentStatus = %q, want %q", got.ContentStatus, storage.ContentStatusThin)
	}
	if len(got.Metadata) != 0 {
		t.Errorf("Metadata = %v, want empty", got.Metadata)
	}
	if got.VersionHash != "v1" || got.RegistryURL != "https://registry.example/thin" {
		t.Errorf("provenance = %q/%q, want v1/https://registry.example/thin", got.VersionHash, got.RegistryURL)
	}
}

// EntityQueryConformance pins EntityFilter.Query and EntityStore.Resolve
// across drivers.
//
// Query is a case-insensitive (ASCII) substring match over the slug, the
// title and every alias, applied in the store before Limit, so a match
// sorted after any number of non-matching entities is still found. LIKE
// metacharacters in the query match literally. Resolve finds an entity by
// exact slug, else by exact alias, and reports storage.ErrNotFound for
// anything else, however the mention is spelled.
func EntityQueryConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	es := drv.Entities()
	seed := []*storage.Entity{
		{Slug: "aa.filler-1", Title: "Filler one", Namespace: "aa"},
		{Slug: "aa.filler-2", Title: "Filler two", Namespace: "aa"},
		{Slug: "ui.checkout-flow", Title: "Checkout Flow", Namespace: "ui"},
		{Slug: "ui.cart", Title: "Shopping Cart", Namespace: "ui", Aliases: []string{"Basket", "trolley"}},
		{Slug: "ops.rate_limit", Title: "100% uptime", Namespace: "ops"},
		{Slug: "zz.late-match", Title: "Zebra CHECKOUT page", Namespace: "zz"},
	}
	for _, e := range seed {
		e.CreatedAt, e.UpdatedAt = fixtureTime(), fixtureTime()
		if err := es.Upsert(ctx, e); err != nil {
			t.Fatalf("seed %s: %v", e.Slug, err)
		}
	}
	// An entity stored without aliases must not break the alias match.
	if err := es.UpsertThin(ctx, &storage.Entity{
		Slug: "zz.thin", Title: "Thin stub", Namespace: "zz",
		CreatedAt: fixtureTime(), UpdatedAt: fixtureTime(),
	}); err != nil {
		t.Fatalf("seed thin: %v", err)
	}

	slugs := func(es []*storage.Entity) []string {
		out := make([]string, 0, len(es))
		for _, e := range es {
			out = append(out, e.Slug)
		}
		return out
	}

	queries := []struct {
		name   string
		filter storage.EntityFilter
		want   []string
	}{
		{"slug substring", storage.EntityFilter{Query: "cart"}, []string{"ui.cart"}},
		{"title substring, any case", storage.EntityFilter{Query: "checkout"}, []string{"ui.checkout-flow", "zz.late-match"}},
		{"upper-case query", storage.EntityFilter{Query: "SHOPPING"}, []string{"ui.cart"}},
		{"alias substring, any case", storage.EntityFilter{Query: "basK"}, []string{"ui.cart"}},
		{"second alias", storage.EntityFilter{Query: "trolley"}, []string{"ui.cart"}},
		{"percent is literal", storage.EntityFilter{Query: "100%"}, []string{"ops.rate_limit"}},
		{"lone percent is literal", storage.EntityFilter{Query: "%"}, []string{"ops.rate_limit"}},
		{"underscore is literal", storage.EntityFilter{Query: "_"}, []string{"ops.rate_limit"}},
		{"no match", storage.EntityFilter{Query: "nothing-like-this"}, nil},
		{"query with namespace", storage.EntityFilter{Query: "checkout", Namespace: "zz"}, []string{"zz.late-match"}},
		{"limit applies after the match", storage.EntityFilter{Query: "checkout", Limit: 1}, []string{"ui.checkout-flow"}},
		{"offset applies after the match", storage.EntityFilter{Query: "checkout", Limit: 1, Offset: 1}, []string{"zz.late-match"}},
		{"match past non-matching rows", storage.EntityFilter{Query: "zebra", Limit: 1}, []string{"zz.late-match"}},
		{"thin stub by title", storage.EntityFilter{Query: "stub"}, []string{"zz.thin"}},
	}
	for _, q := range queries {
		t.Run("query/"+q.name, func(t *testing.T) {
			got, err := es.List(ctx, q.filter)
			if err != nil {
				t.Fatalf("List(%+v): %v", q.filter, err)
			}
			if g := slugs(got); !equalStrings(g, q.want) {
				t.Fatalf("List(%+v) = %v; want %v", q.filter, g, q.want)
			}
		})
	}

	t.Run("empty query lists everything", func(t *testing.T) {
		got, err := es.List(ctx, storage.EntityFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(seed)+1 {
			t.Fatalf("List() = %v; want all %d entities", slugs(got), len(seed)+1)
		}
	})

	resolves := []struct {
		mention, want string
	}{
		{"ui.cart", "ui.cart"},
		{"Basket", "ui.cart"},
		{"trolley", "ui.cart"},
	}
	for _, r := range resolves {
		t.Run("resolve/"+r.mention, func(t *testing.T) {
			got, err := es.Resolve(ctx, r.mention)
			if err != nil {
				t.Fatalf("Resolve(%q): %v", r.mention, err)
			}
			if got.Slug != r.want {
				t.Fatalf("Resolve(%q) = %s; want %s", r.mention, got.Slug, r.want)
			}
		})
	}
	// Resolve is exact: a substring, a different case, or a mention that
	// needs quoting in any encoding names nothing.
	for _, mention := range []string{"cart", "basket", "no.such", `quo"te`, "back\\slash", "ctl\x7f", "tab\tbed", ""} {
		t.Run("resolve miss/"+mention, func(t *testing.T) {
			got, err := es.Resolve(ctx, mention)
			if !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("Resolve(%q) = %v, %v; want storage.ErrNotFound", mention, got, err)
			}
		})
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// EntityNamespaceConformance pins EntityStore.Namespaces and
// EntityFilter.Namespaces across drivers.
//
// Namespaces lists each distinct namespace of the stored entities once,
// ascending, the empty namespace included. A non-empty
// EntityFilter.Namespaces keeps only entities in one of the listed
// namespaces and is applied in the store before Limit and Offset, so a
// page holds Limit matching entities whenever that many exist past
// Offset, however many non-matching ones sort ahead of them, and walking
// the offsets visits every match exactly once. It composes with
// Namespace, Query and ContentStatus by intersection, and a listed
// namespace that holds no entity matches nothing.
func EntityNamespaceConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	es := drv.Entities()
	seed := []*storage.Entity{
		{Slug: "a.1", Title: "Alpha one", Namespace: "hidden"},
		{Slug: "a.2", Title: "Alpha two", Namespace: "hidden"},
		{Slug: "a.3", Title: "Alpha three", Namespace: "hidden"},
		{Slug: "b.1", Title: "Bravo one", Namespace: "shown.one"},
		{Slug: "b.2", Title: "Bravo two", Namespace: "hidden"},
		{Slug: "c.1", Title: "Charlie one", Namespace: "shown.two"},
		{Slug: "c.2", Title: "Charlie two", Namespace: "shown.one"},
		{Slug: "d.1", Title: "Delta one", Namespace: ""},
		{Slug: "e.1", Title: "Echo one", Namespace: "shown.two"},
	}
	for _, e := range seed {
		e.CreatedAt, e.UpdatedAt = fixtureTime(), fixtureTime()
		if err := es.Upsert(ctx, e); err != nil {
			t.Fatalf("seed %s: %v", e.Slug, err)
		}
	}
	if err := es.UpsertThin(ctx, &storage.Entity{
		Slug: "f.thin", Title: "Foxtrot stub", Namespace: "shown.two",
		CreatedAt: fixtureTime(), UpdatedAt: fixtureTime(),
	}); err != nil {
		t.Fatalf("seed thin: %v", err)
	}

	slugs := func(es []*storage.Entity) []string {
		out := make([]string, 0, len(es))
		for _, e := range es {
			out = append(out, e.Slug)
		}
		return out
	}

	t.Run("distinct namespaces", func(t *testing.T) {
		got, err := es.Namespaces(ctx)
		if err != nil {
			t.Fatalf("Namespaces: %v", err)
		}
		want := []string{"", "hidden", "shown.one", "shown.two"}
		if !equalStrings(got, want) {
			t.Fatalf("Namespaces() = %q; want %q", got, want)
		}
	})

	shown := []string{"shown.one", "shown.two"}
	lists := []struct {
		name   string
		filter storage.EntityFilter
		want   []string
	}{
		{"restricts to the set", storage.EntityFilter{Namespaces: shown},
			[]string{"b.1", "c.1", "c.2", "e.1", "f.thin"}},
		{"limit applies after the restriction", storage.EntityFilter{Namespaces: shown, Limit: 2},
			[]string{"b.1", "c.1"}},
		{"offset applies after the restriction", storage.EntityFilter{Namespaces: shown, Limit: 2, Offset: 2},
			[]string{"c.2", "e.1"}},
		{"last short page", storage.EntityFilter{Namespaces: shown, Limit: 2, Offset: 4},
			[]string{"f.thin"}},
		{"past the end", storage.EntityFilter{Namespaces: shown, Limit: 2, Offset: 6}, nil},
		{"empty namespace is listable", storage.EntityFilter{Namespaces: []string{""}}, []string{"d.1"}},
		{"unknown namespace matches nothing", storage.EntityFilter{Namespaces: []string{"no.such"}}, nil},
		{"intersects namespace", storage.EntityFilter{Namespaces: shown, Namespace: "shown.two"},
			[]string{"c.1", "e.1", "f.thin"}},
		{"namespace outside the set", storage.EntityFilter{Namespaces: shown, Namespace: "hidden"}, nil},
		{"intersects query", storage.EntityFilter{Namespaces: shown, Query: "one", Limit: 1},
			[]string{"b.1"}},
		{"intersects content status", storage.EntityFilter{Namespaces: shown, ContentStatus: storage.ContentStatusThin},
			[]string{"f.thin"}},
	}
	for _, l := range lists {
		t.Run("list/"+l.name, func(t *testing.T) {
			got, err := es.List(ctx, l.filter)
			if err != nil {
				t.Fatalf("List(%+v): %v", l.filter, err)
			}
			if g := slugs(got); !equalStrings(g, l.want) {
				t.Fatalf("List(%+v) = %v; want %v", l.filter, g, l.want)
			}
		})
	}
}

// EntityIdentityKeyConformance pins the lateral identity key of an entity:
// only CreateWithIdentityKey writes it (Upsert and UpsertThin never do, and
// replacing an entity keeps it), a key and a slug name at most one entity,
// a refused create writes nothing, and the lookup answers a restricted
// viewer exactly as Get does.
func EntityIdentityKeyConformance(t *testing.T, drv storage.StorageDriver) { //nolint:gocyclo // one flat list of subtests
	t.Helper()
	ctx := context.Background()
	es := drv.Entities()
	now := fixtureTime()
	ent := func(slug string) *storage.Entity {
		return &storage.Entity{Slug: slug, Title: slug, Namespace: "lateral.profile", CreatedAt: now, UpdatedAt: now}
	}
	const (
		key      = "x/profile/jack"
		jackSlug = "x.jack"
	)

	t.Run("Upsert never writes the key", func(t *testing.T) {
		forged := ent("forged")
		forged.IdentityKey = key
		if err := es.Upsert(ctx, forged); err != nil {
			t.Fatal(err)
		}
		forgedThin := ent("forged.thin")
		forgedThin.IdentityKey = key
		if err := es.UpsertThin(ctx, forgedThin); err != nil {
			t.Fatal(err)
		}
		if _, err := es.GetByIdentityKey(ctx, key); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("GetByIdentityKey after Upsert with a key = %v, want ErrNotFound", err)
		}
	})

	t.Run("create then look up", func(t *testing.T) {
		if err := es.CreateWithIdentityKey(ctx, ent(jackSlug), key); err != nil {
			t.Fatalf("CreateWithIdentityKey: %v", err)
		}
		got, err := es.GetByIdentityKey(ctx, key)
		if err != nil || got.Slug != jackSlug || got.IdentityKey != key {
			t.Fatalf("GetByIdentityKey = %+v, %v", got, err)
		}
		if got, err := es.Get(ctx, jackSlug); err != nil || got.IdentityKey != key {
			t.Fatalf("Get after create = %+v, %v", got, err)
		}
		list, err := es.List(ctx, storage.EntityFilter{Query: jackSlug})
		if err != nil || len(list) != 1 || list[0].IdentityKey != key {
			t.Fatalf("List = %+v, %v", list, err)
		}
	})

	t.Run("List filters by key", func(t *testing.T) {
		got, err := es.List(ctx, storage.EntityFilter{IdentityKey: key})
		if err != nil || len(got) != 1 || got[0].Slug != jackSlug {
			t.Fatalf("List(IdentityKey) = %+v, %v", got, err)
		}
		if got, err := es.List(ctx, storage.EntityFilter{IdentityKey: "x/profile/none"}); err != nil || len(got) != 0 {
			t.Fatalf("List(unknown key) = %+v, %v", got, err)
		}
	})

	t.Run("replacing the entity keeps the key", func(t *testing.T) {
		if err := es.Upsert(ctx, &storage.Entity{Slug: jackSlug, Title: "renamed", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
		if got, err := es.GetByIdentityKey(ctx, key); err != nil || got.Title != "renamed" {
			t.Fatalf("after replace = %+v, %v", got, err)
		}
	})

	t.Run("a key and a slug name one entity", func(t *testing.T) {
		if err := es.CreateWithIdentityKey(ctx, ent("x.other"), key); !errors.Is(err, storage.ErrAlreadyExists) {
			t.Fatalf("second holder of the key = %v, want ErrAlreadyExists", err)
		}
		if _, err := es.Get(ctx, "x.other"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("a refused create left an entity: %v", err)
		}
		if err := es.CreateWithIdentityKey(ctx, ent(jackSlug), "x/profile/other"); !errors.Is(err, storage.ErrAlreadyExists) {
			t.Fatalf("taken slug = %v, want ErrAlreadyExists", err)
		}
		if got, _ := es.Get(ctx, jackSlug); got == nil || got.IdentityKey != key {
			t.Fatalf("a refused create changed the entity: %+v", got)
		}
		if err := es.CreateWithIdentityKey(ctx, ent("forged"), "x/profile/forged"); !errors.Is(err, storage.ErrAlreadyExists) {
			t.Fatalf("slug of an existing plain entity = %v, want ErrAlreadyExists", err)
		}
	})

	t.Run("empty key and unknown key", func(t *testing.T) {
		if err := es.CreateWithIdentityKey(ctx, ent("x.empty"), ""); err == nil {
			t.Fatal("empty key accepted")
		}
		if _, err := es.GetByIdentityKey(ctx, "x/profile/zed"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("unknown key = %v, want ErrNotFound", err)
		}
	})

	t.Run("a restricted viewer cannot learn the entity exists", func(t *testing.T) {
		for _, v := range []scopedViewer{viewerNothing, viewerOfType("note", "prn_note")} {
			scoped := storage.ScopedDriver(v, drv)
			if _, err := scoped.Entities().GetByIdentityKey(ctx, key); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("restricted GetByIdentityKey = %v, want ErrNotFound", err)
			}
			if _, err := scoped.Entities().Get(ctx, jackSlug); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("restricted Get = %v, want ErrNotFound (premise)", err)
			}
			if err := scoped.Entities().CreateWithIdentityKey(ctx, ent("x.viewer"), "x/profile/viewer"); !errors.Is(err, storage.ErrRestrictedViewer) {
				t.Fatalf("restricted CreateWithIdentityKey = %v, want ErrRestrictedViewer", err)
			}
		}
		if got, err := storage.ScopedDriver(viewerUnrestricted, drv).Entities().GetByIdentityKey(ctx, key); err != nil || got.Slug != jackSlug {
			t.Fatalf("owner GetByIdentityKey = %+v, %v", got, err)
		}
	})
}

// LateralEdgeUniquenessConformance pins that a parent refers to an entity
// at most once, and a candidate is discovered by a parent at most once: a
// second refers_to_canonical or discovered_by edge between the same nodes is
// ErrAlreadyExists and leaves one edge (the guard a check-then-insert
// cannot give), while other edge types between the same nodes are free.
func LateralEdgeUniquenessConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{ID: "rtc-parent", Type: "note", TextContent: "p", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	edge := func(id, typ string) *storage.Edge {
		return &storage.Edge{ID: id, FromType: "object", FromID: "rtc-parent", ToType: "entity", ToID: "ctxt://entity/x.profile.jack", EdgeType: typ, Weight: 1, CreatedAt: now}
	}
	if err := drv.Edges().Create(ctx, edge("rtc-1", "refers_to_canonical")); err != nil {
		t.Fatalf("first edge: %v", err)
	}
	if err := drv.Edges().Create(ctx, edge("rtc-2", "refers_to_canonical")); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Fatalf("second refers_to_canonical edge = %v, want ErrAlreadyExists", err)
	}
	// discovered_by (candidate -> parent) is likewise one per pair.
	disc := func(id string) *storage.Edge {
		return &storage.Edge{ID: id, FromType: "object", FromID: "rtc-parent", ToType: "object", ToID: "rtc-parent-2", EdgeType: "discovered_by", Weight: 1, CreatedAt: now}
	}
	if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{ID: "rtc-parent-2", Type: "note", TextContent: "p2", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := drv.Edges().Create(ctx, disc("rtc-d1")); err != nil {
		t.Fatalf("first discovered_by edge: %v", err)
	}
	if err := drv.Edges().Create(ctx, disc("rtc-d2")); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Fatalf("second discovered_by edge = %v, want ErrAlreadyExists", err)
	}
	if err := drv.Edges().Create(ctx, edge("rtc-3", "mentions")); err != nil {
		t.Fatalf("another edge type between the same nodes: %v", err)
	}
	edges, err := drv.Edges().ListFrom(ctx, "object", "rtc-parent")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range edges {
		if e.EdgeType == "refers_to_canonical" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d refers_to_canonical edges, want 1", n)
	}
}

// OrphanPlaceholderConformance pins SweepOrphanPlaceholders: it deletes
// the rows mentions made once nothing names them, and nothing else.
func OrphanPlaceholderConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	entities := drv.Entities()
	placeholder := func(slug string) *storage.Entity {
		return &storage.Entity{Slug: slug, Title: storage.MentionTitle(slug), Namespace: "person", CreatedAt: now, UpdatedAt: now}
	}
	aliased, registered, titled := placeholder("person/aliased"), placeholder("person/registered"), placeholder("person/titled")
	aliased.Aliases = []string{"dee"}
	registered.RegistryURL = "https://registry.example/people"
	titled.Title = "Someone Else"
	for _, e := range []*storage.Entity{
		placeholder("person/orphan-name"), placeholder("person/orphan_two"),
		placeholder("person/mentioned"), placeholder("person/mentioning"), placeholder("person/with-query"), placeholder("person/with-fragment"), placeholder("concept/c#"),
		aliased, registered, titled,
	} {
		if err := entities.UpsertThin(ctx, e); err != nil {
			t.Fatalf("UpsertThin %s: %v", e.Slug, err)
		}
	}
	described, full := placeholder("person/described"), placeholder("person/full")
	described.ContentStatus, described.Description = storage.ContentStatusThin, "met in Lisbon"
	full.ContentStatus = storage.ContentStatusFull
	noted := placeholder("person/noted")
	noted.ContentStatus, noted.Metadata = storage.ContentStatusThin, map[string]any{"role": "ops"}
	for _, e := range []*storage.Entity{described, full, noted} {
		if err := entities.Upsert(ctx, e); err != nil {
			t.Fatalf("Upsert %s: %v", e.Slug, err)
		}
	}
	const node = "ctxt://entity/"
	for id, to := range map[string]string{
		"orphan-e1": "person/mentioned", "orphan-e2": "person/with-query?v=1", "orphan-e3": "person/with-fragment#bio", "orphan-e5": "concept/c#",
	} {
		if err := drv.Edges().Create(ctx, &storage.Edge{ID: id, FromType: "object", FromID: "obj-x",
			ToType: "entity", ToID: node + to, EdgeType: storage.EdgeTypeMentions, CreatedAt: now}); err != nil {
			t.Fatalf("Create edge: %v", err)
		}
	}
	if err := drv.Edges().Create(ctx, &storage.Edge{ID: "orphan-e4", FromType: "entity", FromID: node + "person/mentioning",
		ToType: "object", ToID: "obj-x", EdgeType: storage.EdgeTypeMentionedIn, CreatedAt: now}); err != nil {
		t.Fatalf("Create edge: %v", err)
	}

	if n, err := entities.SweepOrphanPlaceholders(ctx); err != nil || n != 2 {
		t.Errorf("SweepOrphanPlaceholders = %d, %v; want 2, nil", n, err)
	}
	for _, slug := range []string{"person/orphan-name", "person/orphan_two"} {
		if _, err := entities.Get(ctx, slug); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("Get(%s) after the sweep: %v, want ErrNotFound", slug, err)
		}
	}
	for _, slug := range []string{
		"person/mentioned", "person/mentioning", "person/with-query", "person/with-fragment", "concept/c#",
		"person/aliased", "person/registered", "person/titled", "person/described", "person/full", "person/noted",
	} {
		if _, err := entities.Get(ctx, slug); err != nil {
			t.Errorf("Get(%s) after the sweep: %v, want it kept", slug, err)
		}
	}
	if n, err := entities.SweepOrphanPlaceholders(ctx); err != nil || n != 0 {
		t.Errorf("second SweepOrphanPlaceholders = %d, %v; want 0, nil", n, err)
	}
}

// SweepWhileWritingConformance pins that no mention edge outlives its
// entity when SweepOrphanPlaceholders runs while WriteMentionEdges does.
func SweepWhileWritingConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	const writers, each = 4, 40
	var writing, sweeping sync.WaitGroup
	done := make(chan struct{})
	sweeping.Add(1)
	go func() {
		defer sweeping.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if _, err := drv.Entities().SweepOrphanPlaceholders(ctx); err != nil {
				t.Errorf("SweepOrphanPlaceholders: %v", err)
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	for w := range writers {
		writing.Add(1)
		go func() {
			defer writing.Done()
			for i := range each {
				u := uri.URI{Scheme: "ctxt", Namespace: "entity", ID: fmt.Sprintf("person/racer-%d-%d", w, i)}
				obj := &storage.KnowledgeObject{ID: fmt.Sprintf("obj-racer-%d-%d", w, i)}
				targets := []uri.URI{u}
				edges := storage.MentionEdges(obj, targets, false, fixtureTime())
				if _, err := storage.WriteMentionEdges(ctx, drv.Entities(), drv.Edges(), targets, edges, fixtureTime()); err != nil {
					t.Errorf("WriteMentionEdges %s: %v", u.ID, err)
					return
				}
			}
		}()
	}
	writing.Wait()
	close(done)
	sweeping.Wait()
	for w := range writers {
		for i := range each {
			slug := fmt.Sprintf("person/racer-%d-%d", w, i)
			if _, err := drv.Entities().Get(ctx, slug); err != nil {
				t.Errorf("Get(%s): %v, want it kept: an edge names it", slug, err)
			}
		}
	}
}
