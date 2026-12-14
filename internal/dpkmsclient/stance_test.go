package dpkmsclient_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	uri "hop.top/cite/scheme"
)

// A conditional patch (IfVersion) applies only at that version: a stale
// one is a CONFLICT (exit 4) and writes nothing; the current one applies
// and the object moves one version on.
func TestObjects_UpdateObjectIfVersion(t *testing.T) {
	srv := startObjects(t)
	ctx := context.Background()
	c := roleClient(t, srv, dpkmstest.RoleAdmin)
	obj, err := c.GetObject(ctx, "o-1")
	if err != nil {
		t.Fatal(err)
	}
	v := obj.Version

	_, err = c.UpdateObject(ctx, "o-1", dpkmsclient.ObjectPatch{Title: strp("stale"), IfVersion: v + 1})
	if e := envelope(t, err); e.ExitCode != 4 {
		t.Fatalf("stale version: exit %d, want 4", e.ExitCode)
	}
	if got, _ := srv.Driver.Objects().Get(ctx, "o-1"); got.Version != v {
		t.Fatalf("stale patch wrote: version %d, want %d", got.Version, v)
	}

	agree := storage.StanceAgree
	got, err := c.UpdateObject(ctx, "o-1", dpkmsclient.ObjectPatch{
		Stance: storage.OptionalStance{Set: true, Value: &agree}, IfVersion: v,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != v+1 || got.Stance == nil || *got.Stance != agree {
		t.Fatalf("patched = version %d stance %v", got.Version, got.Stance)
	}
}

// A restricted principal setting a stance is refused (403
// OWNER_ONLY_FIELD, exit 5).
func TestObjects_UpdateObjectStanceOwnerOnly(t *testing.T) {
	srv := startObjects(t)
	agree := storage.StanceAgree
	_, err := roleClient(t, srv, dpkmstest.RoleWriter).UpdateObject(context.Background(), "o-1",
		dpkmsclient.ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: &agree}})
	if e := envelope(t, err); e.ExitCode != 5 {
		t.Fatalf("writer stance: exit %d, want 5", e.ExitCode)
	}
}

// The facets answer carries the stance counts for the owner only.
func TestObjects_ObjectFacetsStance(t *testing.T) {
	srv := startObjects(t)
	ctx := context.Background()
	if _, err := srv.Driver.Objects().SetStance(ctx, "o-1", storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceDisagree), At: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	owner, err := roleClient(t, srv, dpkmstest.RoleAdmin).ObjectFacets(ctx, dpkmsclient.ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if owner.Data["(none)"] != 3 || owner.Stance[string(storage.StanceDisagree)] != 1 || len(owner.Stance) != len(storage.Stances) {
		t.Fatalf("owner facets = %+v", owner)
	}
	reader, err := roleClient(t, srv, dpkmstest.RoleReader).ObjectFacets(ctx, dpkmsclient.ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if reader.Stance != nil {
		t.Fatalf("reader got stance facets %v", reader.Stance)
	}
}

// The stance spread of an entity: the owner's counts; a restricted
// principal is refused (exit 5); an unknown entity is NOT_FOUND (exit 3).
func TestEntities_StanceSpread(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, drv, dpkmstest.WithKeys())
	ctx := context.Background()
	now := time.Now().Truncate(time.Second)
	if err := drv.Entities().Upsert(ctx, &storage.Entity{Slug: "acme/api", Title: "Acme API", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	lean := storage.StanceLeanAgree
	obj := &storage.KnowledgeObject{
		ID: "o-spread", Type: "note", RawContent: "on the api", ContentHash: "sha256:o-spread",
		Status: storage.ObjectStatusActive, Stance: &lean, CreatedAt: now, UpdatedAt: now,
	}
	if err := drv.Objects().Create(ctx, obj); err != nil {
		t.Fatal(err)
	}
	u, _ := mentions.Parse("@acme.api")
	for _, e := range storage.MentionEdges(obj, []uri.URI{u}, true, now) {
		if err := drv.Edges().Create(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	spread, err := roleClient(t, srv, dpkmstest.RoleAdmin).EntityStanceSpread(ctx, "acme.api", "")
	if err != nil {
		t.Fatal(err)
	}
	if spread.Total != 1 || spread.ByStance[string(storage.StanceLeanAgree)] != 1 || spread.ByStance["none"] != 0 {
		t.Fatalf("spread = %+v", spread)
	}
	_, err = roleClient(t, srv, dpkmstest.RoleReader).EntityStanceSpread(ctx, "acme.api", "")
	if e := envelope(t, err); e.ExitCode != 5 {
		t.Fatalf("reader: exit %d, want 5", e.ExitCode)
	}
	_, err = roleClient(t, srv, dpkmstest.RoleAdmin).EntityStanceSpread(ctx, "acme.nothing", "")
	if e := envelope(t, err); e.ExitCode != 3 {
		t.Fatalf("unknown entity: exit %d, want 3", e.ExitCode)
	}
}

// searchHistory is every search history entry the instance holds.
func searchHistory(t *testing.T, srv *dpkmstest.Server) []*storage.SearchHistoryEntry {
	t.Helper()
	got, err := srv.Driver.SearchHistory().List(context.Background(), storage.SearchHistoryFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// NoHistory keeps an RSQL search and a find out of the caller's search
// history; without it both are recorded.
func TestSearchAndFind_NoHistory(t *testing.T) {
	srv := startObjects(t)
	ctx := context.Background()
	c := roleClient(t, srv, dpkmstest.RoleAdmin)

	if _, _, err := c.Search(ctx, dpkmsclient.SearchRequest{Query: "type==note", Limit: 5, NoHistory: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Find(ctx, dpkmsclient.FindRequest{Query: "summary", Mode: dpkmsclient.FindModeFTS, NoHistory: true}); err != nil {
		t.Fatal(err)
	}
	if got := searchHistory(t, srv); len(got) != 0 {
		t.Fatalf("opted-out searches recorded: %d entries", len(got))
	}

	if _, _, err := c.Search(ctx, dpkmsclient.SearchRequest{Query: "type==note", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Find(ctx, dpkmsclient.FindRequest{Query: "summary", Mode: dpkmsclient.FindModeFTS}); err != nil {
		t.Fatal(err)
	}
	if got := searchHistory(t, srv); len(got) != 2 {
		t.Fatalf("recorded %d entries, want 2", len(got))
	}
}

// The facets and stance spread types decode what the service encodes.
func TestStanceReadsWireParity(t *testing.T) {
	for _, pair := range []struct{ client, server reflect.Type }{
		{reflect.TypeFor[dpkmsclient.ObjectFacetCounts](), reflect.TypeFor[service.ObjectFacetsResult]()},
		{reflect.TypeFor[dpkmsclient.StanceSpread](), reflect.TypeFor[service.StanceSpread]()},
	} {
		client, server := wireShape(pair.client), wireShape(pair.server)
		if !reflect.DeepEqual(client, server) {
			t.Errorf("%s vs %s: wire shapes differ\nclient: %v\nserver: %v", pair.client, pair.server, client, server)
		}
	}
}
