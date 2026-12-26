package storagetest

import (
	"context"
	"errors"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// JobScrubConformance pins the scrub of a finished job's user content on
// both erasure paths: deleting the object the job produced, and a
// tombstone for the job's source key. Each keeps the job row but no
// longer the payload, note, hints, mentions, data or ambient context the
// caller sent.
func JobScrubConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	now := fixtureTime()
	t.Run("object delete", func(t *testing.T) {
		if err := drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: "scrub-obj", Type: "text", RawContent: "scrub me", ContentHash: "sha256:scrub-obj",
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("Create object: %v", err)
		}
		createScrubJob(ctx, t, drv, &storage.Job{ID: "scrub-job", ResultID: "scrub-obj"})
		if err := drv.Objects().Delete(ctx, "scrub-obj"); err != nil {
			t.Fatalf("Delete object: %v", err)
		}
		assertJobScrubbed(ctx, t, drv, "scrub-job")
	})
	t.Run("tombstone", func(t *testing.T) {
		createScrubJob(ctx, t, drv, &storage.Job{ID: "scrub-job-src", UserSourceKey: "scrub-src"})
		if err := drv.Tombstones().Put(ctx, &storage.ErasureTombstone{SourceKey: "scrub-src", Source: "test"}); err != nil {
			t.Fatalf("Put tombstone: %v", err)
		}
		assertJobScrubbed(ctx, t, drv, "scrub-job-src")
	})
	t.Run("capture after the tombstone", func(t *testing.T) {
		job := &storage.Job{ID: "scrub-late", UserSourceKey: "scrub-src", Type: "ingest:text", Status: storage.JobPending,
			Payload: "scrub me", Pipeline: "text.short", CreatedAt: now, UpdatedAt: now}
		if err := drv.Jobs().Create(ctx, job); !errors.Is(err, storage.ErrSourceErased) {
			t.Fatalf("Create job for an erased source: %v, want ErrSourceErased", err)
		}
		if got, err := drv.Jobs().Get(ctx, job.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("refused job was stored: %+v, %v", got, err)
		}
		job.ID, job.UserSourceKey = "scrub-other", "another-src"
		if err := drv.Jobs().Create(ctx, job); err != nil {
			t.Errorf("Create job for another source: %v", err)
		}
	})
}

// createScrubJob stores a completed job carrying every user field the
// scrub must clear; j supplies the ID and the link to the erased item.
func createScrubJob(ctx context.Context, t *testing.T, drv storage.StorageDriver, j *storage.Job) {
	t.Helper()
	now := fixtureTime()
	j.Type, j.Status, j.Payload, j.Pipeline = "ingest:text", storage.JobCompleted, "scrub me", "text.short"
	j.MaxRetries, j.CreatedAt, j.UpdatedAt = 1, now, now
	j.UserNote, j.UserHints, j.UserMentions = "private note", []string{"secret-hint"}, []string{"Private Person"}
	j.UserData, j.UserAmbient = map[string]any{"k": "v"}, &storage.AmbientContext{Source: "clipboard"}
	if err := drv.Jobs().Create(ctx, j); err != nil {
		t.Fatalf("Create job: %v", err)
	}
}

func assertJobScrubbed(ctx context.Context, t *testing.T, drv storage.StorageDriver, id string) {
	t.Helper()
	j, err := drv.Jobs().Get(ctx, id)
	if err != nil || j == nil {
		t.Fatalf("Get job: %v", err)
	}
	if j.Payload != "" || j.UserNote != "" || len(j.UserHints) != 0 || len(j.UserMentions) != 0 ||
		len(j.UserData) != 0 || j.UserAmbient != nil {
		t.Errorf("after scrub: payload %q note %q hints %v mentions %v data %v ambient %+v, want all empty",
			j.Payload, j.UserNote, j.UserHints, j.UserMentions, j.UserData, j.UserAmbient)
	}
}
