package storagetest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// RunGovernanceConformance exercises HoldStore, TombstoneStore, and
// ObligationStore across SQLite and Postgres drivers.
func RunGovernanceConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	t.Run("holds", func(t *testing.T) { testHoldStore(t, drv) })
	t.Run("holds keyed per source", func(t *testing.T) { testHoldsKeyedPerSource(t, drv) })
	t.Run("tombstones", func(t *testing.T) { testTombstoneStore(t, drv) })
	t.Run("obligations", func(t *testing.T) { testObligationStore(t, drv) })
}

func testHoldStore(t *testing.T, drv storage.StorageDriver) {
	holds := drv.Holds()
	if holds == nil {
		t.Fatal("Holds() returned nil")
	}
	objID := "obj-hold-conf-1"
	srcKey := "bos://core.documents/documents_01h455vb4pex5vsknk084sn02q"
	t0 := time.Date(2026, 11, 24, 1, 0, 0, 0, time.UTC)

	seedStackedHolds(t, holds, objID, srcKey, t0)
	verifyStackedHoldRelease(t, holds, objID, t0)
}

func seedStackedHolds(t *testing.T, holds storage.HoldStore, objID, srcKey string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()

	if held, err := holds.IsHeld(ctx, objID); err != nil || held {
		t.Fatalf("fresh object IsHeld = (%v, %v), want (false, nil)", held, err)
	}
	for i, h := range []*storage.ObjectHold{
		{ObjectID: objID, SourceKey: srcKey, HoldID: "legal_holds_1", Source: "bos", Reason: "audit freeze", PlacedBy: "authority:bos", PlacedAt: t0},
		// Idempotent duplicate on same (object_id, source, hold_id).
		{ObjectID: objID, SourceKey: srcKey, HoldID: "legal_holds_1", Source: "bos", PlacedBy: "authority:bos", PlacedAt: t0.Add(time.Minute)},
		// Second concurrent hold stacks on same object.
		{ObjectID: objID, SourceKey: srcKey, HoldID: "legal_holds_2", Source: "bos", Reason: "dispute", PlacedBy: "authority:bos", PlacedAt: t0.Add(2 * time.Minute)},
	} {
		stored, err := holds.Place(ctx, h)
		if err != nil {
			t.Fatalf("Place %s: %v", h.HoldID, err)
		}
		if want := i != 1; stored != want {
			t.Fatalf("Place #%d stored = %v, want %v", i, stored, want)
		}
		if i == 1 && (!h.PlacedAt.Equal(t0) || h.Reason != "audit freeze") {
			t.Fatalf("duplicate Place answered %+v, want the hold in force (placed %v, reason %q)", h, t0, "audit freeze")
		}
	}

	active, err := holds.ListActive(ctx, objID)
	if err != nil || len(active) != 2 {
		t.Fatalf("ListActive = (%d, %v), want 2", len(active), err)
	}
	byKey, err := holds.ListActiveBySourceKey(ctx, srcKey)
	if err != nil || len(byKey) != 2 {
		t.Fatalf("ListActiveBySourceKey = (%d, %v), want 2", len(byKey), err)
	}
	he := &storage.HoldError{ObjectID: objID, Holds: active}
	if !errors.Is(he, storage.ErrObjectHeld) || !strings.Contains(he.Error(), "legal_holds_1") || !strings.Contains(he.Error(), "bos") {
		t.Fatalf("HoldError formatting/wrap wrong: %q", he.Error())
	}
}

func verifyStackedHoldRelease(t *testing.T, holds storage.HoldStore, objID string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()

	// Release first hold: object MUST stay held by second hold.
	ok, err := holds.Release(ctx, objID, "bos", "legal_holds_1", "authority:bos", "audit closed", t0.Add(3*time.Minute))
	if err != nil || !ok {
		t.Fatalf("Release h1 = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := holds.Release(ctx, objID, "bos", "legal_holds_1", "authority:bos", "repeat", t0.Add(4*time.Minute)); err != nil || ok {
		t.Fatalf("repeat Release h1 = (%v, %v), want (false, nil)", ok, err)
	}
	if held, err := holds.IsHeld(ctx, objID); err != nil || !held {
		t.Fatalf("after releasing 1 of 2 holds: IsHeld = (%v, %v), want (true, nil)", held, err)
	}

	filtered, err := holds.ListAllActive(ctx, storage.HoldFilter{HoldID: "legal_holds_2", Source: "bos"})
	if err != nil || len(filtered) != 1 || filtered[0].HoldID != "legal_holds_2" {
		t.Fatalf("ListAllActive filter = (%+v, %v), want 1 match", filtered, err)
	}

	// Release second hold: object is now unheld.
	if ok, err := holds.Release(ctx, objID, "bos", "legal_holds_2", "authority:bos", "dispute settled", t0.Add(5*time.Minute)); err != nil || !ok {
		t.Fatalf("Release h2 = (%v, %v), want (true, nil)", ok, err)
	}
	if held, err := holds.IsHeld(ctx, objID); err != nil || held {
		t.Fatalf("after releasing all holds: IsHeld = (%v, %v), want (false, nil)", held, err)
	}
}

// testHoldsKeyedPerSource pins that an active hold is keyed by object,
// source and hold id: two sources may each hold an object under the same
// hold id, each placement is stored and answered as stored, and a release
// names its source and releases only that source's hold.
func testHoldsKeyedPerSource(t *testing.T, drv storage.StorageDriver) {
	for _, order := range [][2]string{{"operator", "bos"}, {"bos", "operator"}} {
		t.Run(order[0]+" first", func(t *testing.T) { holdsKeyedPerSourceIn(t, drv.Holds(), order[0], order[1]) })
	}
}

// holdsKeyedPerSourceIn has first then second hold one object under one
// hold id, then releases first's hold, then second's.
func holdsKeyedPerSourceIn(t *testing.T, holds storage.HoldStore, first, second string) {
	ctx := context.Background()
	t0 := time.Date(2026, 11, 24, 3, 0, 0, 0, time.UTC)
	objID := "obj-keyed-" + first
	a := placeKeyed(t, holds, objID, first, t0)
	b := placeKeyed(t, holds, objID, second, t0.Add(time.Minute))
	if a.ID == b.ID {
		t.Fatalf("both placements answered hold %s", a.ID)
	}
	if got := activeSources(t, holds, objID); len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatalf("active sources = %v", got)
	}

	// The first source releases: the second's hold stays in force.
	if ok, err := holds.Release(ctx, objID, first, "case-42", first, "done", t0.Add(2*time.Minute)); err != nil || !ok {
		t.Fatalf("Release %s = (%v, %v), want (true, nil)", first, ok, err)
	}
	if got := activeSources(t, holds, objID); len(got) != 1 || got[0] != second {
		t.Fatalf("after releasing %s, active sources = %v", first, got)
	}
	if ok, err := holds.Release(ctx, objID, first, "case-42", first, "again", t0.Add(3*time.Minute)); err != nil || ok {
		t.Fatalf("repeat Release %s = (%v, %v), want (false, nil)", first, ok, err)
	}
	if held, err := holds.IsHeld(ctx, objID); err != nil || !held {
		t.Fatalf("IsHeld = (%v, %v), want (true, nil)", held, err)
	}
	if ok, err := holds.Release(ctx, objID, second, "case-42", second, "done", t0.Add(4*time.Minute)); err != nil || !ok {
		t.Fatalf("Release %s = (%v, %v), want (true, nil)", second, ok, err)
	}
	if held, err := holds.IsHeld(ctx, objID); err != nil || held {
		t.Fatalf("after both releases IsHeld = (%v, %v), want (false, nil)", held, err)
	}
}

// placeKeyed places hold case-42 on objID under source and checks it was
// stored and answered under that source.
func placeKeyed(t *testing.T, holds storage.HoldStore, objID, source string, at time.Time) storage.ObjectHold {
	t.Helper()
	h := &storage.ObjectHold{ObjectID: objID, HoldID: "case-42", Source: source, Reason: source + " reason", PlacedBy: source, PlacedAt: at}
	stored, err := holds.Place(context.Background(), h)
	if err != nil || !stored {
		t.Fatalf("Place %s on %s = (%v, %v), want (true, nil)", source, objID, stored, err)
	}
	if h.Source != source {
		t.Fatalf("Place %s answered source %q", source, h.Source)
	}
	return *h
}

// activeSources lists the sources of objID's active holds, in placement
// order.
func activeSources(t *testing.T, holds storage.HoldStore, objID string) []string {
	t.Helper()
	active, err := holds.ListActive(context.Background(), objID)
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	out := make([]string, 0, len(active))
	for _, h := range active {
		out = append(out, h.Source)
	}
	return out
}

func testTombstoneStore(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	ts := drv.Tombstones()
	if ts == nil {
		t.Fatal("Tombstones() returned nil")
	}

	key := "bos://core.documents/documents_erased_1"
	if exists, err := ts.Exists(ctx, key); err != nil || exists {
		t.Fatalf("fresh Exists = (%v, %v), want (false, nil)", exists, err)
	}
	t0 := time.Date(2026, 11, 24, 2, 0, 0, 0, time.UTC)
	if err := ts.Put(ctx, &storage.ErasureTombstone{
		SourceKey:    key,
		Source:       "bos",
		ObligationID: "ob-erase-1",
		ErasedAt:     t0,
		ErasedBy:     "authority:bos",
	}); err != nil {
		t.Fatalf("Put tombstone: %v", err)
	}
	// Idempotent put.
	if err := ts.Put(ctx, &storage.ErasureTombstone{SourceKey: key, Source: "bos", ErasedAt: t0.Add(time.Minute)}); err != nil {
		t.Fatalf("idempotent Put tombstone: %v", err)
	}
	if exists, err := ts.Exists(ctx, key); err != nil || !exists {
		t.Fatalf("Exists after Put = (%v, %v), want (true, nil)", exists, err)
	}
	got, err := ts.Get(ctx, key)
	if err != nil || got.ObligationID != "ob-erase-1" {
		t.Fatalf("Get tombstone = (%+v, %v)", got, err)
	}
	if _, err := ts.Get(ctx, "bos://core.documents/missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing tombstone err = %v, want ErrNotFound", err)
	}
	list, err := ts.List(ctx, 10, 0)
	if err != nil || len(list) == 0 {
		t.Fatalf("List tombstones = (%d, %v)", len(list), err)
	}
}

func testObligationStore(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	obs := drv.Obligations()
	if obs == nil {
		t.Fatal("Obligations() returned nil")
	}
	const authority, owner = storage.ObligationOriginAuthority, storage.ObligationOriginOwner

	if _, err := obs.Get(ctx, authority, "ob-missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("missing obligation err = %v, want ErrNotFound", err)
	}

	rec := &storage.ObligationRecord{
		Origin:        authority,
		ID:            "peer_obligation_1",
		Kind:          "hold",
		RequestSHA256: "sha256:aaa",
		State:         "applied",
		StatusJSON:    `{"id":"peer_obligation_1","state":"applied"}`,
	}
	if err := obs.Save(ctx, rec); err != nil {
		t.Fatalf("Save obligation: %v", err)
	}
	got, err := obs.Get(ctx, authority, rec.ID)
	if err != nil || got.State != "applied" || got.RequestSHA256 != "sha256:aaa" || got.Origin != authority {
		t.Fatalf("Get obligation = (%+v, %v)", got, err)
	}
	// Same id + same request hash updates cleanly.
	rec.StatusJSON = `{"id":"peer_obligation_1","state":"applied","v":2}`
	if err := obs.Save(ctx, rec); err != nil {
		t.Fatalf("idempotent Save obligation: %v", err)
	}
	// Same id + DIFFERENT request hash returns ErrObligationIDReused.
	dup := &storage.ObligationRecord{
		Origin:        authority,
		ID:            rec.ID,
		Kind:          "hold",
		RequestSHA256: "sha256:bbb",
		State:         "applied",
		StatusJSON:    `{}`,
	}
	if err := obs.Save(ctx, dup); !errors.Is(err, storage.ErrObligationIDReused) {
		t.Fatalf("Save with different hash err = %v, want ErrObligationIDReused", err)
	}
	testObligationOrigins(t, obs, rec)
}

// testObligationOrigins checks the owner's id space against rec, an
// authority record already saved.
func testObligationOrigins(t *testing.T, obs storage.ObligationStore, rec *storage.ObligationRecord) {
	ctx := context.Background()
	const authority, owner = storage.ObligationOriginAuthority, storage.ObligationOriginOwner

	// The owner's id space is its own: the authority's id is not found
	// there, and the owner sending the same id with another body stores
	// a second record, leaving the authority's as it was.
	if _, err := obs.Get(ctx, owner, rec.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("owner Get of an authority id err = %v, want ErrNotFound", err)
	}
	mine := &storage.ObligationRecord{
		Origin:        owner,
		ID:            rec.ID,
		Kind:          "erase",
		RequestSHA256: "sha256:ccc",
		State:         "accepted",
		StatusJSON:    `{"id":"peer_obligation_1","state":"accepted"}`,
	}
	if err := obs.Save(ctx, mine); err != nil {
		t.Fatalf("owner Save of an id the authority used: %v", err)
	}
	got, err := obs.Get(ctx, owner, rec.ID)
	if err != nil || got.Kind != "erase" || got.RequestSHA256 != "sha256:ccc" || got.Origin != owner {
		t.Fatalf("owner Get = (%+v, %v)", got, err)
	}
	got, err = obs.Get(ctx, authority, rec.ID)
	if err != nil || got.Kind != "hold" || got.RequestSHA256 != "sha256:aaa" || got.StatusJSON != rec.StatusJSON {
		t.Fatalf("authority record changed by the owner's: (%+v, %v)", got, err)
	}

	if err := obs.Save(ctx, &storage.ObligationRecord{ID: "no-origin", Kind: "hold", RequestSHA256: "x", State: "applied", StatusJSON: `{}`}); err == nil {
		t.Fatal("Save without an origin succeeded")
	}
}
