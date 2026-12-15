package service

import (
	"errors"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The lateral brain owns the lifecycle policy (state, window); the
// instance stores what it is given.
func testLifecycle() *LateralLifecycle {
	return &LateralLifecycle{State: "probationary", DiscoveredAt: "2026-12-01T10:00:00Z", ExpiresAt: "2027-02-01T10:00:00Z"}
}

func candReq(key string) LateralCandidateRequest {
	return LateralCandidateRequest{
		ParentID: "parent", URL: "https://x.com/jack", Title: "jack", CandidateType: "x_profile",
		Strategy: "XStrategy", IdentityKey: key, Preview: map[string]any{"username": "jack", "name": "Jack D"},
		Lifecycle: testLifecycle(),
	}
}

func TestAddLateralCandidate_StoresTheCallersLifecycleAndDiscoveredByEdge(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")

	res, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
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
	if obj.Type != "lateral_candidate" || obj.Source != "https://x.com/jack" || meta["candidate_type"] != "x_profile" ||
		meta["discovered_by"] != "parent" || meta["identity_key"] != "x/profile/jack" {
		t.Fatalf("object %+v", obj)
	}
	if life["state"] != "probationary" || life["discovered_at"] != "2026-12-01T10:00:00Z" || life["expires_at"] != "2027-02-01T10:00:00Z" {
		t.Fatalf("lifecycle not stored as given: %+v", life)
	}
	edges, _ := svc.store.Edges().ListFrom(ctx, "object", res.CandidateID)
	if len(edges) != 1 || edges[0].EdgeType != "discovered_by" || edges[0].ToID != "parent" {
		t.Fatalf("edges %+v", edges)
	}
}

func TestAddLateralCandidate_LifecycleIsValidatedNotDefaulted(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	bad := map[string]*LateralLifecycle{
		"missing":          nil,
		"wrong state":      {State: "promoted", DiscoveredAt: "2026-12-01T10:00:00Z", ExpiresAt: "2027-02-01T10:00:00Z"},
		"no expires_at":    {State: "probationary", DiscoveredAt: "2026-12-01T10:00:00Z"},
		"bad timestamp":    {State: "probationary", DiscoveredAt: "yesterday", ExpiresAt: "2027-02-01T10:00:00Z"},
		"expires before":   {State: "probationary", DiscoveredAt: "2026-12-01T10:00:00Z", ExpiresAt: "2026-11-01T10:00:00Z"},
		"expires at start": {State: "probationary", DiscoveredAt: "2026-12-01T10:00:00Z", ExpiresAt: "2026-12-01T10:00:00Z"},
	}
	for name, lc := range bad {
		req := candReq("")
		req.Lifecycle = lc
		if _, err := svc.AddLateralCandidate(ctx, req); !errors.Is(err, ErrInvalidLateralCandidate) {
			t.Errorf("%s: %v, want ErrInvalidLateralCandidate", name, err)
		}
	}
}

func TestAddLateralCandidate_SameIdentityKeyIsNotAddedTwice(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	first, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
	if err != nil {
		t.Fatal(err)
	}
	if !second.Existing || second.CandidateID != first.CandidateID {
		t.Fatalf("first %+v second %+v", first, second)
	}
}

func TestAddLateralCandidate_KnownEntityGetsOneEdgeOnly(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	if err := svc.store.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "jack"}); err != nil {
		t.Fatal(err)
	}
	req := LateralCandidateRequest{ParentID: "parent", RefersToEntity: "x.profile.jack"}
	res, err := svc.AddLateralCandidate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.CandidateID != "" || res.Edge != "refers_to_canonical" || res.Existing {
		t.Fatalf("result %+v", res)
	}
	again, err := svc.AddLateralCandidate(ctx, req)
	if err != nil || !again.Existing || again.Edge != "refers_to_canonical" {
		t.Fatalf("repeat: %+v, %v", again, err)
	}
	edges, _ := svc.store.Edges().ListFrom(ctx, "object", "parent")
	if len(edges) != 1 || edges[0].EdgeType != "refers_to_canonical" || edges[0].ToType != "entity" || edges[0].ToID != "ctxt://entity/x.profile.jack" {
		t.Fatalf("edges after a repeat %+v", edges)
	}
}

func TestAddLateralCandidate_Refusals(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	cases := map[string]LateralCandidateRequest{
		"no parent":      {URL: "https://x.com/a", CandidateType: "x_profile", Lifecycle: testLifecycle()},
		"no url":         {ParentID: "parent", CandidateType: "x_profile", Lifecycle: testLifecycle()},
		"no type":        {ParentID: "parent", URL: "https://x.com/a", Lifecycle: testLifecycle()},
		"bad scheme":     {ParentID: "parent", URL: "javascript:alert(1)", CandidateType: "x_profile", Lifecycle: testLifecycle()},
		"url and entity": {ParentID: "parent", URL: "https://x.com/a", CandidateType: "x_profile", RefersToEntity: "e", Lifecycle: testLifecycle()},
	}
	for name, req := range cases {
		if _, err := svc.AddLateralCandidate(ctx, req); !errors.Is(err, ErrInvalidLateralCandidate) {
			t.Errorf("%s: %v, want ErrInvalidLateralCandidate", name, err)
		}
	}
	missing := candReq("")
	missing.ParentID = "missing"
	if _, err := svc.AddLateralCandidate(ctx, missing); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing parent: %v", err)
	}
	if _, err := svc.AddLateralCandidate(ctx, LateralCandidateRequest{ParentID: "parent", RefersToEntity: "nope"}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing entity: %v", err)
	}
}

func addJack(t *testing.T, svc *Service) string {
	t.Helper()
	added, err := svc.AddLateralCandidate(ownerCtx(), candReq("x/profile/jack"))
	if err != nil {
		t.Fatal(err)
	}
	return added.CandidateID
}

func TestPromoteLateralCandidate_CreatesKeyedEntityAndMarksPromoted(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	id := addJack(t, svc)
	res, err := svc.PromoteLateralCandidate(ctx, id)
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
	obj, _ := svc.store.Objects().Get(ctx, id)
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	if life["state"] != "promoted" || life["promoted_at"] == nil || life["expires_at"] != "2027-02-01T10:00:00Z" {
		t.Fatalf("lifecycle %+v", life)
	}
	again, err := svc.PromoteLateralCandidate(ctx, id)
	if err != nil || !again.Existing || again.EntitySlug != res.EntitySlug {
		t.Fatalf("again %+v, %v", again, err)
	}
}

// A promotion that created the entity but failed to mark the candidate is
// completed by the next call, not refused.
func TestPromoteLateralCandidate_FinishesAnInterruptedPromotion(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	id := addJack(t, svc)
	if err := svc.store.Entities().CreateWithIdentityKey(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "jack"}, "x/profile/jack"); err != nil {
		t.Fatal(err)
	}
	res, err := svc.PromoteLateralCandidate(ctx, id)
	if err != nil || !res.Existing || res.EntitySlug != "x.profile.jack" {
		t.Fatalf("result %+v, %v", res, err)
	}
	obj, _ := svc.store.Objects().Get(ctx, id)
	if life, _ := obj.Metadata["lifecycle"].(map[string]any); life["state"] != "promoted" {
		t.Fatalf("candidate not marked: %+v", life)
	}
}

// Promotion checks before it writes: it never overwrites an entity that
// holds the slug, and never moves a key held by another entity.
func TestPromoteLateralCandidate_RefusesBeforeWriting(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	id := addJack(t, svc)

	if err := svc.store.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "someone else's entity", Description: "keep me"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, id); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Fatalf("slug held by a plain entity: %v, want ErrAlreadyExists", err)
	}
	if e, _ := svc.store.Entities().Get(ctx, "x.profile.jack"); e == nil || e.Title != "someone else's entity" || e.Description != "keep me" || e.IdentityKey != "" {
		t.Fatalf("the plain entity was overwritten: %+v", e)
	}

	svc2 := newTestService(t)
	seedLinkObjects(t, svc2, "parent")
	id2 := addJack(t, svc2)
	if err := svc2.store.Entities().CreateWithIdentityKey(ownerCtx(), &storage.Entity{Slug: "other.slug", Title: "other"}, "x/profile/jack"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc2.PromoteLateralCandidate(ownerCtx(), id2); !errors.Is(err, storage.ErrAlreadyExists) {
		t.Fatalf("key held by another entity: %v, want ErrAlreadyExists", err)
	}
	if _, err := svc2.store.Entities().Get(ownerCtx(), "x.profile.jack"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("a refused promotion left an entity: %v", err)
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
	req := candReq("")
	req.URL, req.CandidateType = "https://example.com/a", "web_page"
	keyless, err := svc.AddLateralCandidate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, keyless.CandidateID); !errors.Is(err, ErrInvalidLateralCandidate) {
		t.Errorf("no identity key: %v", err)
	}
}
