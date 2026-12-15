package apistore

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/identity"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/materialize"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
)

// An in-process dpkms over a real sqlite store, reached through the real
// client: the daemon's view of the canonical store.
func instance(t *testing.T) (*dpkmsclient.Client, storage.StorageDriver) {
	t.Helper()
	drv := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, drv)
	c, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	if err := drv.Objects().Create(context.Background(), &storage.KnowledgeObject{ID: "parent", Type: "note", TextContent: "a post", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	return c, drv
}

func TestGraph_FindByIdentityKey(t *testing.T) {
	c, drv := instance(t)
	ctx := context.Background()
	g := Graph{C: c}
	if _, err := g.FindByIdentityKey(ctx, "x/profile/jack"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("unknown key: %v", err)
	}
	now := time.Now().Truncate(time.Second)
	if err := drv.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "jack", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := drv.Entities().SetIdentityKey(ctx, "x.profile.jack", "x/profile/jack"); err != nil {
		t.Fatal(err)
	}
	if id, err := g.FindByIdentityKey(ctx, "x/profile/jack"); err != nil || id != "x.profile.jack" {
		t.Fatalf("known key: %q, %v", id, err)
	}
	if _, err := g.FindByURL(ctx, "https://x.com/jack"); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("FindByURL: %v", err)
	}
}

// The whole path on a real store: a new author becomes a probationary
// candidate; once promoted, the same author resolves to the entity and
// the parent gets an edge, with no second candidate.
func TestSink_NewAuthorThenKnownAuthor(t *testing.T) {
	c, drv := instance(t)
	ctx := context.Background()
	sink := materialize.NewSink(identity.NewResolver(Graph{C: c}), materialize.New(Store{C: c}))
	author := lateral.Candidate{
		URL: "https://x.com/jack", CandidateType: "x_profile", Strategy: "XStrategy",
		IdentityKey: "x/profile/jack", Preview: map[string]any{"username": "jack", "name": "Jack"},
	}
	parent := lateral.CapturedEvent{ObjectID: "parent"}

	if err := sink.Accept(ctx, parent, author); err != nil {
		t.Fatalf("new author: %v", err)
	}
	cands, _, err := drv.Objects().List(ctx, storage.ObjectFilter{Type: "lateral_candidate"})
	if err != nil || len(cands) != 1 || cands[0].Source != author.URL {
		t.Fatalf("candidates %+v, %v", cands, err)
	}
	if k, _ := cands[0].Metadata["identity_key"].(string); k != author.IdentityKey {
		t.Fatalf("candidate identity key %q", k)
	}

	if _, err := c.PromoteLateralCandidate(ctx, cands[0].ID); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if err := sink.Accept(ctx, parent, author); err != nil {
		t.Fatalf("known author: %v", err)
	}
	after, _, _ := drv.Objects().List(ctx, storage.ObjectFilter{Type: "lateral_candidate"})
	if len(after) != 1 {
		t.Fatalf("known author produced a candidate: %d objects", len(after))
	}
	edges, _ := drv.Edges().ListFrom(ctx, "object", "parent")
	var refers int
	for _, e := range edges {
		if e.EdgeType == "refers_to_canonical" && e.ToID == "ctxt://entity/x.profile.jack" {
			refers++
		}
	}
	if refers != 1 {
		t.Fatalf("parent edges %+v", edges)
	}
}

func TestMain(m *testing.M) {
	os.Exit(testguard.Main(m, nil))
}
