package storagetest

import (
	"context"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// AnchorConformance pins the text-quote anchor of a highlight capture:
// Job.UserAnchor is stored with the job and comes back on every read,
// the worker's claim included ("" reads back as none); and an
// ObjectFilter with HasAnchor keeps only the objects of a source whose
// metadata carries an anchor. Deleting an object scrubs the anchor from
// the finished job that produced it, as the job's other user content.
func AnchorConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	anchor := storage.QuoteAnchor{Exact: "the quote", Prefix: "before ", Suffix: " after"}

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

	const page = "https://example.com/anchored"
	objs := drv.Objects()
	mkObj := func(id, source string, at time.Time, meta map[string]any) {
		t.Helper()
		if err := objs.Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: id, Source: source, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, Metadata: meta, CreatedAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatalf("Create object %s: %v", id, err)
		}
	}
	withAnchor := func() map[string]any {
		var m map[string]any
		anchor.SetOn(&m)
		return m
	}
	mkObj("anc-hl-2", page, now.Add(2*time.Minute), withAnchor())
	mkObj("anc-hl-1", page, now.Add(time.Minute), withAnchor())
	mkObj("anc-plain", page, now, map[string]any{"title": "no anchor"})
	mkObj("anc-other", "https://example.com/other", now, withAnchor())

	got, total, err := objs.List(ctx, storage.ObjectFilter{Source: page, HasAnchor: true, Sort: "created_at", Dir: "asc", Limit: 10})
	if err != nil {
		t.Fatalf("List objects: %v", err)
	}
	var ids []string
	for _, o := range got {
		ids = append(ids, o.ID)
	}
	if total != 2 || len(ids) != 2 || ids[0] != "anc-hl-1" || ids[1] != "anc-hl-2" {
		t.Fatalf("List HasAnchor: %v (total %d), want [anc-hl-1 anc-hl-2]", ids, total)
	}
	if a, ok := storage.AnchorOf(got[0].Metadata); !ok || a != anchor {
		t.Errorf("stored anchor %+v (%v), want %+v", a, ok, anchor)
	}

	if err := jobs.Create(ctx, &storage.Job{
		ID: "anc-job-done", Type: "ingest:text", Status: storage.JobCompleted, Payload: "x", Pipeline: "text.short",
		ResultID: "anc-hl-1", MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserAnchor: anchor,
	}); err != nil {
		t.Fatalf("Create finished job: %v", err)
	}
	if err := objs.Delete(ctx, "anc-hl-1"); err != nil {
		t.Fatalf("Delete object: %v", err)
	}
	done, err := jobs.Get(ctx, "anc-job-done")
	if err != nil || done == nil {
		t.Fatalf("Get finished job: %v", err)
	}
	if !done.UserAnchor.IsZero() {
		t.Errorf("after delete: job anchor %+v, want none", done.UserAnchor)
	}
}
