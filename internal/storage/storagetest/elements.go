package storagetest

import (
	"context"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ElementsConformance pins an element capture's parts on the job:
// Job.UserElements is stored with the job, in order, and comes back on
// every read, the worker's claim included ("" reads back as none); an
// erasure tombstone on the job's source key clears them with the job's
// other user content; and deleting an object clears them on the finished
// job that produced it.
func ElementsConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	refs := storage.ElementRefs{{Selector: "#second", Heading: "Second part"}, {Selector: "main > table"}}
	elementsJobs(t, drv, refs)
	elementsTombstone(t, drv, refs)
	elementsScrub(t, drv, refs)
}

func elementsJobs(t *testing.T, drv storage.StorageDriver, refs storage.ElementRefs) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	jobs := drv.Jobs()
	for id, r := range map[string]storage.ElementRefs{"el-job-1": refs, "el-job-2": nil} {
		if err := jobs.Create(ctx, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: id, Pipeline: "text.short",
			MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserElements: r,
		}); err != nil {
			t.Fatalf("Create job %s: %v", id, err)
		}
		got, err := jobs.Get(ctx, id)
		if err != nil || got == nil {
			t.Fatalf("Get job %s: %v", id, err)
		}
		if !slices.Equal(got.UserElements, r) {
			t.Errorf("Get job %s: elements %+v, want %+v", id, got.UserElements, r)
		}
	}
	claimed, err := jobs.AcquireNext(ctx)
	if err != nil || claimed == nil {
		t.Fatalf("AcquireNext: %v", err)
	}
	if want := map[string]storage.ElementRefs{"el-job-1": refs}[claimed.ID]; !slices.Equal(claimed.UserElements, want) {
		t.Errorf("AcquireNext %s: elements %+v, want %+v", claimed.ID, claimed.UserElements, want)
	}
	list, _, err := jobs.List(ctx, storage.JobFilter{Limit: 10})
	if err != nil {
		t.Fatalf("List jobs: %v", err)
	}
	seen := false
	for _, j := range list {
		if j.ID == "el-job-1" {
			seen = true
			if !slices.Equal(j.UserElements, refs) {
				t.Errorf("List: elements %+v, want %+v", j.UserElements, refs)
			}
		}
	}
	if !seen {
		t.Errorf("List: el-job-1 not listed")
	}
}

func elementsTombstone(t *testing.T, drv storage.StorageDriver, refs storage.ElementRefs) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	const key = "https://example.com/elements#el:0123456789abcdef"
	if err := drv.Jobs().Create(ctx, &storage.Job{
		ID: "el-job-held", Type: "ingest:text", Status: storage.JobCompleted, Payload: "x", Pipeline: "text.short",
		MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserSourceKey: key, UserElements: refs,
	}); err != nil {
		t.Fatalf("Create job: %v", err)
	}
	if err := drv.Tombstones().Put(ctx, &storage.ErasureTombstone{SourceKey: key, Source: "https://example.com/elements"}); err != nil {
		t.Fatalf("Put tombstone: %v", err)
	}
	got, err := drv.Jobs().Get(ctx, "el-job-held")
	if err != nil || got == nil {
		t.Fatalf("Get job: %v", err)
	}
	if len(got.UserElements) != 0 {
		t.Errorf("after tombstone: job elements %+v, want none", got.UserElements)
	}
}

func elementsScrub(t *testing.T, drv storage.StorageDriver, refs storage.ElementRefs) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	meta := map[string]any{"title": "el-obj"}
	refs.SetOn(&meta)
	if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "el-obj", Type: "text", RawContent: "el-obj", Source: "https://example.com/elements", ContentHash: "sha256:el-obj",
		Status: storage.ObjectStatusActive, Metadata: meta, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("Create object: %v", err)
	}
	if err := drv.Jobs().Create(ctx, &storage.Job{
		ID: "el-job-done", Type: "ingest:text", Status: storage.JobCompleted, Payload: "x", Pipeline: "text.short",
		ResultID: "el-obj", MaxRetries: 1, CreatedAt: now, UpdatedAt: now, UserElements: refs,
	}); err != nil {
		t.Fatalf("Create finished job: %v", err)
	}
	if err := drv.Objects().Delete(ctx, "el-obj"); err != nil {
		t.Fatalf("Delete object: %v", err)
	}
	done, err := drv.Jobs().Get(ctx, "el-job-done")
	if err != nil || done == nil {
		t.Fatalf("Get finished job: %v", err)
	}
	if len(done.UserElements) != 0 {
		t.Errorf("after delete: job elements %+v, want none", done.UserElements)
	}
	if done.Payload != "" {
		t.Errorf("after delete: job payload %q, want blank", done.Payload)
	}
}
