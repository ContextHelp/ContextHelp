package storagetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// AnchorConformance pins the text-quote anchor of a highlight capture:
// Job.UserAnchor is stored with the job and comes back on every read,
// the worker's claim included ("" reads back as none); an ObjectFilter
// with HasAnchor keeps only the objects of a source whose metadata
// carries an anchor, and with PageSource the highlights of a page whose
// source is the tab URL as it was, found by their selection key; with
// SortCreatedID and AfterKey a page of highlights resumes strictly after
// a position, ties on created_at broken by ID; and deleting an object scrubs the anchor from the finished job that
// produced it, as the job's other user content.
func AnchorConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	anchor := storage.QuoteAnchor{Exact: "the quote", Prefix: "before ", Suffix: " after"}
	anchorJobs(t, drv, anchor)
	anchorFilter(t, drv, anchor)
	anchorPageSource(t, drv, anchor)
	anchorKeyset(t, drv, anchor)
	anchorScrub(t, drv, anchor)
}

func anchorJobs(t *testing.T, drv storage.StorageDriver, anchor storage.QuoteAnchor) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	jobs := drv.Jobs()
	for id, a := range map[string]storage.QuoteAnchor{"anc-job-1": anchor, "anc-job-2": {}} {
		if err := jobs.Create(ctx, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: id, Pipeline: "text.short",
			MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserAnchor: a,
		}); err != nil {
			t.Fatalf("Create job %s: %v", id, err)
		}
		got, err := jobs.Get(ctx, id)
		if err != nil || got == nil {
			t.Fatalf("Get job %s: %v", id, err)
		}
		if got.UserAnchor != a {
			t.Errorf("Get job %s: anchor %+v, want %+v", id, got.UserAnchor, a)
		}
	}
	claimed, err := jobs.AcquireNext(ctx)
	if err != nil || claimed == nil {
		t.Fatalf("AcquireNext: %v", err)
	}
	if want := map[string]storage.QuoteAnchor{"anc-job-1": anchor}[claimed.ID]; claimed.UserAnchor != want {
		t.Errorf("AcquireNext %s: anchor %+v, want %+v", claimed.ID, claimed.UserAnchor, want)
	}
	list, _, err := jobs.List(ctx, storage.JobFilter{Limit: 10})
	if err != nil {
		t.Fatalf("List jobs: %v", err)
	}
	for _, j := range list {
		if j.ID == "anc-job-1" && j.UserAnchor != anchor {
			t.Errorf("List: anchor %+v, want %+v", j.UserAnchor, anchor)
		}
	}
}

func anchorFilter(t *testing.T, drv storage.StorageDriver, anchor storage.QuoteAnchor) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	const page = "https://example.com/anchored"
	objs := drv.Objects()
	mkObj := func(id, source string, at time.Time, anchored bool) {
		t.Helper()
		meta := map[string]any{"title": id}
		if anchored {
			anchor.SetOn(&meta)
		}
		if err := objs.Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: id, Source: source, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, Metadata: meta, CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatalf("Create object %s: %v", id, err)
		}
	}
	mkObj("anc-hl-2", page, now.Add(2*time.Minute), true)
	mkObj("anc-hl-1", page, now.Add(time.Minute), true)
	mkObj("anc-plain", page, now, false)
	mkObj("anc-other", "https://example.com/other", now, true)

	got, total, err := objs.List(ctx, storage.ObjectFilter{Source: page, HasAnchor: true, Sort: "created_at", Dir: "asc", Limit: 10})
	if err != nil {
		t.Fatalf("List objects: %v", err)
	}
	ids := make([]string, 0, len(got))
	for _, o := range got {
		ids = append(ids, o.ID)
	}
	if total != 2 || len(ids) != 2 || ids[0] != "anc-hl-1" || ids[1] != "anc-hl-2" {
		t.Fatalf("List HasAnchor: %v (total %d), want [anc-hl-1 anc-hl-2]", ids, total)
	}
	if a, ok := storage.AnchorOf(got[0].Metadata); !ok || a != anchor {
		t.Errorf("stored anchor %+v (%v), want %+v", a, ok, anchor)
	}
}

// anchorPageSource: a page's highlights by its canonical URL, whatever
// tab URL they were captured from (source), by the selection key
// <canonical>#sel:<hash>, or by a key equal to the URL; LIKE wildcards in
// the URL are literal, and a key of another page sharing the prefix is
// not matched.
func anchorPageSource(t *testing.T, drv storage.StorageDriver, anchor storage.QuoteAnchor) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	const page = "https://example.com/p_1?id=7&q=a%20b"
	objs := drv.Objects()
	mk := func(id, source, key string, at time.Time, anchored bool) {
		t.Helper()
		meta := map[string]any{"title": id}
		if anchored {
			anchor.SetOn(&meta)
		}
		if err := objs.Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: id, Source: source, SourceKey: key, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, Metadata: meta, CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatalf("Create object %s: %v", id, err)
		}
	}
	mk("pgs-tab", "https://example.com/p_1?utm_source=feed&id=7&q=a%20b#comments", page+"#sel:0123456789abcdef", now.Add(time.Minute), true)
	mk("pgs-src", page, "", now.Add(2*time.Minute), true)
	mk("pgs-key", "https://example.com/elsewhere", page, now.Add(3*time.Minute), true)
	mk("pgs-plain", page, page+"#sel:1111111111111111", now.Add(4*time.Minute), false)
	mk("pgs-near", "https://example.com/p_1?id=77", "https://example.com/p_1?id=7&q=a%20bc#sel:2222222222222222", now, true)
	mk("pgs-wild", "https://example.com/pX1?id=7&q=aXX20b", "https://example.com/pX1?id=7&q=aXX20b#sel:3333333333333333", now, true)

	got, total, err := objs.List(ctx, storage.ObjectFilter{PageSource: page, HasAnchor: true, Sort: "created_at", Dir: "asc", Limit: 10})
	if err != nil {
		t.Fatalf("List objects: %v", err)
	}
	ids := make([]string, 0, len(got))
	for _, o := range got {
		ids = append(ids, o.ID)
	}
	want := []string{"pgs-tab", "pgs-src", "pgs-key"}
	if total != len(want) || len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] || ids[2] != want[2] {
		t.Fatalf("List PageSource: %v (total %d), want %v", ids, total, want)
	}
}

// anchorKeyset: highlights of a page in (created_at, id) order, the
// next page strictly after the last row's position, so rows sharing a
// created_at are neither repeated nor skipped.
func anchorKeyset(t *testing.T, drv storage.StorageDriver, anchor storage.QuoteAnchor) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	const page = "https://example.com/keyset"
	objs := drv.Objects()
	for _, c := range []struct {
		id string
		at time.Time
	}{{"ks-c", now}, {"ks-a", now}, {"ks-b", now}, {"ks-d", now.Add(time.Minute)}, {"ks-0", now.Add(-time.Minute)}} {
		meta := map[string]any{"title": c.id}
		anchor.SetOn(&meta)
		if err := objs.Create(ctx, &storage.KnowledgeObject{
			ID: c.id, Type: "text", RawContent: c.id, Source: page, ContentHash: "sha256:" + c.id,
			Status: storage.ObjectStatusActive, Metadata: meta, CreatedAt: c.at, UpdatedAt: c.at,
		}); err != nil {
			t.Fatalf("Create object %s: %v", c.id, err)
		}
	}
	var got []string
	var after *storage.ObjectPosition
	for range 10 {
		rows, _, err := objs.List(ctx, storage.ObjectFilter{
			PageSource: page, HasAnchor: true, Sort: storage.SortCreatedID, Dir: "asc", AfterKey: after, Limit: 2,
		})
		if err != nil {
			t.Fatalf("List keyset: %v", err)
		}
		if len(rows) == 0 {
			break
		}
		for _, o := range rows {
			got = append(got, o.ID)
		}
		last := rows[len(rows)-1]
		after = &storage.ObjectPosition{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	want := []string{"ks-0", "ks-a", "ks-b", "ks-c", "ks-d"}
	if len(got) != len(want) {
		t.Fatalf("keyset pages: %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keyset pages: %v, want %v", got, want)
		}
	}
}

// anchorScrub runs after anchorFilter, whose anc-hl-1 it deletes.
func anchorScrub(t *testing.T, drv storage.StorageDriver, anchor storage.QuoteAnchor) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	if err := drv.Jobs().Create(ctx, &storage.Job{
		ID: "anc-job-done", Type: "ingest:text", Status: storage.JobCompleted, Payload: "x", Pipeline: "text.short",
		ResultID: "anc-hl-1", MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserAnchor: anchor,
	}); err != nil {
		t.Fatalf("Create finished job: %v", err)
	}
	if err := drv.Objects().Delete(ctx, "anc-hl-1"); err != nil {
		t.Fatalf("Delete object: %v", err)
	}
	done, err := drv.Jobs().Get(ctx, "anc-job-done")
	if err != nil || done == nil {
		t.Fatalf("Get finished job: %v", err)
	}
	if !done.UserAnchor.IsZero() {
		t.Errorf("after delete: job anchor %+v, want none", done.UserAnchor)
	}
}
