package service

import (
	"errors"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestAddLateralCandidate_NewCandidateIsProbationaryWithDiscoveredByEdge(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")

	res, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{
		ParentID: "parent", URL: "https://x.com/jack", Title: "jack", CandidateType: "x_profile",
		Strategy: "XStrategy", IdentityKey: "x/profile/jack", Preview: map[string]any{"username": "jack"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.CandidateID == "" || res.Edge != "discovered_by" || res.Existing {
		t.Fatalf("result %+v", res)
	}
	obj, err := svc.store.Objects().Get(ctx, res.CandidateID)
	if err != nil {
		t.Fatal(err)
	}
	meta := obj.Metadata
	life, _ := meta["lifecycle"].(map[string]any)
	if obj.Type != "lateral_candidate" || obj.Source != "https://x.com/jack" || meta["kind"] != "lateral_candidate" ||
		meta["candidate_type"] != "x_profile" || meta["discovered_by"] != "parent" || meta["identity_key"] != "x/profile/jack" ||
		life["state"] != "probationary" || life["expires_at"] == nil {
		t.Fatalf("object %+v", obj)
	}
	edges, _ := svc.store.Edges().ListFrom(ctx, "object", res.CandidateID)
	if len(edges) != 1 || edges[0].EdgeType != "discovered_by" || edges[0].ToID != "parent" {
		t.Fatalf("edges %+v", edges)
	}
}

func TestAddLateralCandidate_SameIdentityKeyIsNotAddedTwice(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	req := LateralCandidateRequest{ParentID: "parent", URL: "https://x.com/jack", CandidateType: "x_profile", Strategy: "XStrategy", IdentityKey: "x/profile/jack"}
	first, err := svc.AddLateralCandidate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.AddLateralCandidate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Existing || second.CandidateID != first.CandidateID {
		t.Fatalf("first %+v second %+v", first, second)
	}
}

func TestAddLateralCandidate_KnownEntityGetsAnEdgeOnly(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	if err := svc.store.Entities().Upsert(ctx, &storage.Entity{Slug: "x-profile-jack", Title: "jack"}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{ParentID: "parent", RefersToEntity: "x-profile-jack"})
	if err != nil {
		t.Fatal(err)
	}
	if res.CandidateID != "" || res.Edge != "refers_to_canonical" {
		t.Fatalf("result %+v", res)
	}
	edges, _ := svc.store.Edges().ListFrom(ctx, "object", "parent")
	if len(edges) != 1 || edges[0].EdgeType != "refers_to_canonical" || edges[0].ToType != "entity" || edges[0].ToID != "ctxt://entity/x-profile-jack" {
		t.Fatalf("edges %+v", edges)
	}
}

func TestAddLateralCandidate_Refusals(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	cases := map[string]LateralCandidateRequest{
		"no parent":      {URL: "https://x.com/a", CandidateType: "x_profile"},
		"no url":         {ParentID: "parent", CandidateType: "x_profile"},
		"no type":        {ParentID: "parent", URL: "https://x.com/a"},
		"bad scheme":     {ParentID: "parent", URL: "javascript:alert(1)", CandidateType: "x_profile"},
		"url and entity": {ParentID: "parent", URL: "https://x.com/a", CandidateType: "x_profile", RefersToEntity: "e"},
	}
	for name, req := range cases {
		if _, err := svc.AddLateralCandidate(ctx, req); !errors.Is(err, ErrInvalidLateralCandidate) {
			t.Errorf("%s: %v, want ErrInvalidLateralCandidate", name, err)
		}
	}
	if _, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{ParentID: "missing", URL: "https://x.com/a", CandidateType: "x_profile"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing parent: %v", err)
	}
	if _, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{ParentID: "parent", RefersToEntity: "nope"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing entity: %v", err)
	}
}

func TestPromoteLateralCandidate_CreatesKeyedEntityAndMarksPromoted(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	added, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{
		ParentID: "parent", URL: "https://x.com/jack", Title: "jack", CandidateType: "x_profile",
		Strategy: "XStrategy", IdentityKey: "x/profile/jack", Preview: map[string]any{"name": "Jack D"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.PromoteLateralCandidate(ctx, added.CandidateID)
	if err != nil {
		t.Fatal(err)
	}
	if res.EntitySlug != "x.profile.jack" || res.Existing {
		t.Fatalf("result %+v", res)
	}
	ent, err := svc.store.Entities().GetByIdentityKey(ctx, "x/profile/jack")
	if err != nil || ent.Slug != "x.profile.jack" || ent.Namespace != "x_profile" || ent.Title != "Jack D" {
		t.Fatalf("entity %+v, %v", ent, err)
	}
	obj, _ := svc.store.Objects().Get(ctx, added.CandidateID)
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	if life["state"] != "promoted" || life["promoted_at"] == nil {
		t.Fatalf("lifecycle %+v", life)
	}
	// Promoting again changes nothing.
	again, err := svc.PromoteLateralCandidate(ctx, added.CandidateID)
	if err != nil || !again.Existing || again.EntitySlug != res.EntitySlug {
		t.Fatalf("again %+v, %v", again, err)
	}
}

func TestPromoteLateralCandidate_Refusals(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent", "plain")
	if _, err := svc.PromoteLateralCandidate(ctx, "missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, "plain"); !errors.Is(err, ErrInvalidLateralCandidate) {
		t.Errorf("not a candidate: %v", err)
	}
	keyless, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{ParentID: "parent", URL: "https://example.com/a", CandidateType: "web_page"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, keyless.CandidateID); !errors.Is(err, ErrInvalidLateralCandidate) {
		t.Errorf("no identity key: %v", err)
	}
}
