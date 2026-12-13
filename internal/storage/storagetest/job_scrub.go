package storagetest

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobScrubConformance pins the scrub of a finished job's user content
// when the object it produced is deleted: the delete succeeds and the
// job keeps its row but no longer the note, hints, data or ambient
// context the caller sent.
func JobScrubConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "scrub-obj", Type: "text", RawContent: "scrub me", ContentHash: "sha256:scrub-obj",
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("Create object: %v", err)
	}
	if err := drv.Jobs().Create(ctx, &storage.Job{
		ID: "scrub-job", Type: "ingest:text", Status: storage.JobCompleted, Payload: "scrub me", Pipeline: "text.short",
		ResultID: "scrub-obj", MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
		UserNote: "private note", UserHints: []string{"secret-hint"}, UserData: map[string]any{"k": "v"},
		UserAmbient: &storage.AmbientContext{Source: "clipboard"},
	}); err != nil {
		t.Fatalf("Create job: %v", err)
	}
	if err := drv.Objects().Delete(ctx, "scrub-obj"); err != nil {
		t.Fatalf("Delete object: %v", err)
	}
	j, err := drv.Jobs().Get(ctx, "scrub-job")
	if err != nil || j == nil {
		t.Fatalf("Get job: %v", err)
	}
	if j.Payload != "" || j.UserNote != "" || len(j.UserHints) != 0 || len(j.UserData) != 0 || j.UserAmbient != nil {
		t.Errorf("after delete: payload %q note %q hints %v data %v ambient %+v, want all empty",
			j.Payload, j.UserNote, j.UserHints, j.UserData, j.UserAmbient)
	}
}
