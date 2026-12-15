package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The lateral brain owns the lifecycle policy (state, window); the
// instance stores what it is given.
func testLifecycle() *LateralLifecycle {
	now := time.Now().UTC().Truncate(time.Second)
	return &LateralLifecycle{State: "probationary", DiscoveredAt: now.Add(-time.Hour).Format(time.RFC3339), ExpiresAt: now.Add(60 * 24 * time.Hour).Format(time.RFC3339)}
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

	req := candReq("x/profile/jack")
	res, err := svc.AddLateralCandidate(ctx, req)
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
	want := testLifecycleFor(req.Lifecycle)
	if life["state"] != "probationary" || life["discovered_at"] != want.DiscoveredAt || life["expires_at"] != want.ExpiresAt {
		t.Fatalf("lifecycle not stored as given: %+v want %+v", life, want)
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
	ok := testLifecycle()
	rel := func(d time.Duration) string { return time.Now().UTC().Add(d).Format(time.RFC3339) }
	badCold := "yesterday"
	bad := map[string]*LateralLifecycle{
		"missing":             nil,
		"wrong state":         {State: "promoted", DiscoveredAt: ok.DiscoveredAt, ExpiresAt: ok.ExpiresAt},
		"no expires_at":       {State: "probationary", DiscoveredAt: ok.DiscoveredAt},
		"bad timestamp":       {State: "probationary", DiscoveredAt: "yesterday", ExpiresAt: ok.ExpiresAt},
		"expires before":      {State: "probationary", DiscoveredAt: ok.DiscoveredAt, ExpiresAt: rel(-48 * time.Hour)},
		"expires at start":    {State: "probationary", DiscoveredAt: ok.DiscoveredAt, ExpiresAt: ok.DiscoveredAt},
		"discovered tomorrow": {State: "probationary", DiscoveredAt: rel(24 * time.Hour), ExpiresAt: rel(48 * time.Hour)},
		"bad cold_since":      {State: "probationary", DiscoveredAt: ok.DiscoveredAt, ExpiresAt: ok.ExpiresAt, ColdSince: &badCold},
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
	if life["state"] != "promoted" || life["promoted_at"] == nil || life["expires_at"] != testLifecycleFor(candReq("").Lifecycle).ExpiresAt {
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

// testLifecycleFor is a lifecycle as the service stores it: times in UTC.
func testLifecycleFor(l *LateralLifecycle) LateralLifecycle {
	norm := func(v string) string {
		t, _ := time.Parse(time.RFC3339, v)
		return t.UTC().Format(time.RFC3339)
	}
	return LateralLifecycle{State: l.State, DiscoveredAt: norm(l.DiscoveredAt), ExpiresAt: norm(l.ExpiresAt)}
}

// Times are stored in UTC whatever offset the caller used.
func TestAddLateralCandidate_NormalisesTimesToUTC(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	req := candReq("x/profile/utc")
	loc := time.FixedZone("x", 5*3600)
	now := time.Now()
	req.Lifecycle = &LateralLifecycle{State: "probationary", DiscoveredAt: now.Add(-time.Hour).In(loc).Format(time.RFC3339), ExpiresAt: now.Add(240 * time.Hour).In(loc).Format(time.RFC3339)}
	res, err := svc.AddLateralCandidate(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	obj, _ := svc.store.Objects().Get(ctx, res.CandidateID)
	life, _ := obj.Metadata["lifecycle"].(map[string]any)
	for _, k := range []string{"discovered_at", "expires_at"} {
		if v, _ := life[k].(string); !strings.HasSuffix(v, "Z") {
			t.Errorf("%s = %q, want UTC", k, v)
		}
	}
}

// An add that was interrupted after the object but before its edge is
// completed by the next add, and another parent discovering the same key
// gets its own discovered_by edge to the one candidate.
func TestAddLateralCandidate_ExistingCandidateGetsItsDiscoveredByEdges(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent", "parent2")
	first, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.store.Edges().DeleteByObject(ctx, first.CandidateID); err != nil { // the interrupted add
		t.Fatal(err)
	}
	again, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
	if err != nil || !again.Existing || again.CandidateID != first.CandidateID {
		t.Fatalf("again %+v, %v", again, err)
	}
	second := candReq("x/profile/jack")
	second.ParentID = "parent2"
	other, err := svc.AddLateralCandidate(ctx, second)
	if err != nil || !other.Existing || other.CandidateID != first.CandidateID {
		t.Fatalf("second parent %+v, %v", other, err)
	}
	edges, _ := svc.store.Edges().ListFrom(ctx, "object", first.CandidateID)
	got := map[string]int{}
	for _, e := range edges {
		if e.EdgeType == "discovered_by" {
			got[e.ToID]++
		}
	}
	if got["parent"] != 1 || got["parent2"] != 1 || len(got) != 2 {
		t.Fatalf("discovered_by edges %+v", got)
	}
	// And a repeat adds no duplicate.
	if _, err := svc.AddLateralCandidate(ctx, second); err != nil {
		t.Fatal(err)
	}
	edges, _ = svc.store.Edges().ListFrom(ctx, "object", first.CandidateID)
	if len(edges) != 2 {
		t.Fatalf("%d edges after a repeat, want 2", len(edges))
	}
}

// An expired candidate is not promoted: promotion needs a probationary one.
func TestPromoteLateralCandidate_ExpiredIsNotPromoted(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	id := addJack(t, svc)
	obj, _ := svc.store.Objects().Get(ctx, id)
	obj.Metadata["lifecycle"].(map[string]any)["state"] = "expired"
	if err := svc.store.Objects().Update(ctx, obj); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, id); !errors.Is(err, ErrInvalidLateralCandidate) {
		t.Fatalf("expired candidate: %v, want ErrInvalidLateralCandidate", err)
	}
	if _, err := svc.store.Entities().Get(ctx, "x.profile.jack"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("an expired candidate left an entity: %v", err)
	}
}

// The refers_to_canonical edge is unique in storage: a writer that raced
// past the existence check gets "existing", not an error.
type blindEdges struct{ storage.EdgeStore }

func (blindEdges) ListFrom(context.Context, string, string) ([]*storage.Edge, error) { return nil, nil }

type blindDriver struct{ storage.StorageDriver }

func (d blindDriver) Edges() storage.EdgeStore { return blindEdges{d.StorageDriver.Edges()} }

func TestAddLateralCandidate_RacedRefersToIsExisting(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	if err := svc.store.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "jack"}); err != nil {
		t.Fatal(err)
	}
	req := LateralCandidateRequest{ParentID: "parent", RefersToEntity: "x.profile.jack"}
	if _, err := svc.AddLateralCandidate(ctx, req); err != nil {
		t.Fatal(err)
	}
	svc.store = blindDriver{svc.store} // the existence check can no longer see the edge
	again, err := svc.AddLateralCandidate(ctx, req)
	if err != nil || !again.Existing || again.Edge != "refers_to_canonical" {
		t.Fatalf("raced add: %+v, %v", again, err)
	}
}

// The 409 of a taken slug or key says so plainly.
func TestPromoteLateralCandidate_ConflictMessageNamesTheTakenSlugOrKey(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent")
	id := addJack(t, svc)
	if err := svc.store.Entities().Upsert(ctx, &storage.Entity{Slug: "x.profile.jack", Title: "other"}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.PromoteLateralCandidate(ctx, id)
	if !errors.Is(err, storage.ErrAlreadyExists) || !strings.Contains(err.Error(), "x.profile.jack") || !strings.Contains(err.Error(), "taken") {
		t.Fatalf("message %v", err)
	}
}

// The discovered_by edge of a new candidate is unique in storage: a writer
// that lost the race to link the same pair gets success, not an error.
type clashingEdges struct{ storage.EdgeStore }

func (clashingEdges) Create(_ context.Context, e *storage.Edge) error {
	if e.EdgeType == "discovered_by" {
		return storage.ErrAlreadyExists
	}
	return nil
}

type clashingDriver struct{ storage.StorageDriver }

func (d clashingDriver) Edges() storage.EdgeStore { return clashingEdges{d.StorageDriver.Edges()} }

func TestAddLateralCandidate_RacedDiscoveredByEdgeIsNotAnError(t *testing.T) {
	svc := newTestService(t)
	seedLinkObjects(t, svc, "parent")
	svc.store = clashingDriver{svc.store}
	res, err := svc.AddLateralCandidate(ownerCtx(), candReq("x/profile/raced"))
	if err != nil || res.CandidateID == "" || res.Edge != "discovered_by" {
		t.Fatalf("raced add: %+v, %v", res, err)
	}
}

func TestPromoteLateralCandidate_NoLifecycleSaysSo(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	now := time.Now().Truncate(time.Second)
	if err := svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "bare", Type: ObjectTypeLateralCandidate, CreatedAt: now, UpdatedAt: now,
		Metadata: map[string]any{"identity_key": "x/profile/bare"},
	}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.PromoteLateralCandidate(ctx, "bare")
	if !errors.Is(err, ErrInvalidLateralCandidate) || !strings.Contains(err.Error(), "has no lifecycle state") {
		t.Fatalf("got %v", err)
	}
}

func TestAddLateralCandidate_FutureDiscoveryNamesTheInstanceTime(t *testing.T) {
	svc := newTestService(t)
	seedLinkObjects(t, svc, "parent")
	req := candReq("")
	req.Lifecycle = &LateralLifecycle{State: "probationary", DiscoveredAt: time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339), ExpiresAt: time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)}
	_, err := svc.AddLateralCandidate(ownerCtx(), req)
	if !errors.Is(err, ErrInvalidLateralCandidate) || !strings.Contains(err.Error(), "instance time") {
		t.Fatalf("got %v", err)
	}
}

// The add answer carries the fact the daemon's promotion policy reads:
// the candidate's lifecycle state and the number of DISTINCT parents that
// discovered it. A repeat from the same parent does not raise it.
func TestAddLateralCandidate_ReportsStateAndDistinctDiscoveries(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedLinkObjects(t, svc, "parent", "parent2")
	first, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
	if err != nil || first.Discoveries != 1 || first.State != "probationary" {
		t.Fatalf("first %+v, %v", first, err)
	}
	again, err := svc.AddLateralCandidate(ctx, candReq("x/profile/jack"))
	if err != nil || !again.Existing || again.Discoveries != 1 {
		t.Fatalf("same parent twice %+v, %v", again, err)
	}
	second := candReq("x/profile/jack")
	second.ParentID = "parent2"
	other, err := svc.AddLateralCandidate(ctx, second)
	if err != nil || other.Discoveries != 2 || other.State != "probationary" {
		t.Fatalf("second parent %+v, %v", other, err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, first.CandidateID); err != nil {
		t.Fatal(err)
	}
	after, err := svc.AddLateralCandidate(ctx, second)
	if err != nil || after.State != "promoted" || after.Discoveries != 2 {
		t.Fatalf("after promote %+v, %v", after, err)
	}
}

func seedSourced(t *testing.T, svc *Service, id, source, status string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	if err := svc.store.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: id, Type: "text", Source: source, Status: status, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func addFrom(t *testing.T, svc *Service, parent string) *LateralCandidateResult {
	t.Helper()
	req := candReq("x/profile/jack")
	req.ParentID = parent
	res, err := svc.AddLateralCandidate(ownerCtx(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// Distinct parents are distinct POSTS: one post captured under two
// object ids (two profiles, a page stub plus an item) is one discovery,
// however its URL is spelled (case of the host, default port, fragment,
// trailing slash).
func TestAddLateralCandidate_DiscoveriesCountPostsNotObjectIDs(t *testing.T) {
	svc := newTestService(t)
	seedSourced(t, svc, "a", "https://x.com/jack/status/1", "")
	seedSourced(t, svc, "b", "HTTPS://X.com:443/jack/status/1/#frag", "")
	seedSourced(t, svc, "c", "https://x.com/jack/status/2", "")
	seedSourced(t, svc, "d", "", "") // no source: counted by id
	seedSourced(t, svc, "e", "", "")
	for _, tc := range []struct {
		parent string
		want   int
	}{{"a", 1}, {"b", 1}, {"c", 2}, {"d", 3}, {"e", 4}} {
		if got := addFrom(t, svc, tc.parent).Discoveries; got != tc.want {
			t.Fatalf("after %s: discoveries %d, want %d", tc.parent, got, tc.want)
		}
	}
}

// A discarded or archived parent is not a discovery, nor is one that was
// deleted after its edge was written.
func TestAddLateralCandidate_DiscoveriesSkipDeadParents(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedSourced(t, svc, "live", "https://x.com/jack/status/1", "")
	seedSourced(t, svc, "dis", "https://x.com/jack/status/2", "discarded")
	seedSourced(t, svc, "arc", "https://x.com/jack/status/3", "archived")
	seedSourced(t, svc, "gone", "https://x.com/jack/status/4", "")
	for _, p := range []string{"live", "dis", "arc", "gone"} {
		addFrom(t, svc, p)
	}
	if err := svc.store.Objects().Delete(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	if got := addFrom(t, svc, "live").Discoveries; got != 1 {
		t.Fatalf("discoveries %d, want 1 (only the live parent)", got)
	}
}

// The candidate list is the sweep's read: probationary candidates with
// at least min distinct discoveries, bounded by limit.
func TestListLateralCandidates_FiltersByStateAndDiscoveries(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedSourced(t, svc, "p1", "https://x.com/a/status/1", "")
	seedSourced(t, svc, "p2", "https://x.com/a/status/2", "")
	for i, key := range []string{"x/profile/one", "x/profile/two", "x/profile/three"} {
		for _, p := range []string{"p1", "p2"}[:i%2+1] {
			req := candReq(key)
			req.ParentID, req.URL = p, "https://x.com/"+key
			if _, err := svc.AddLateralCandidate(ctx, req); err != nil {
				t.Fatal(err)
			}
		}
	}
	// one: 1 parent, two: 2 parents, three: 1 parent. Promote two.
	got, err := svc.ListLateralCandidates(ctx, LateralCandidateQuery{State: LateralStateProbationary, MinDiscoveries: 2, Limit: 10})
	if err != nil || len(got) != 1 || got[0].IdentityKey != "x/profile/two" || got[0].Discoveries != 2 {
		t.Fatalf("list %+v, %v", got, err)
	}
	if _, err := svc.PromoteLateralCandidate(ctx, got[0].CandidateID); err != nil {
		t.Fatal(err)
	}
	got, err = svc.ListLateralCandidates(ctx, LateralCandidateQuery{State: LateralStateProbationary, MinDiscoveries: 2, Limit: 10})
	if err != nil || len(got) != 0 {
		t.Fatalf("promoted candidate listed: %+v, %v", got, err)
	}
	all, _ := svc.ListLateralCandidates(ctx, LateralCandidateQuery{State: LateralStateProbationary, Limit: 2})
	if len(all) != 2 {
		t.Fatalf("limit not applied: %d", len(all))
	}
}
