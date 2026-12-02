package cmd

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The duplicates config reaches the pipeline registry the service ingests
// through: its threshold and policy land in BuildOpts, and check_similar
// puts dedup in every embedding pipeline.
func TestNewServiceWiresDuplicatesConfig(t *testing.T) {
	db := setupTestDB(t)
	prev := cfg
	t.Cleanup(func() { cfg = prev })
	dup := config.DuplicatesConfig{Policy: "keep", SimilarityThreshold: 0.9, CheckExact: true, CheckSimilar: true}
	cfg = &config.Config{
		Storage: config.StorageConfig{
			Type: "sqlite",
			Path: filepath.Join(filepath.Dir(db.ConfigPath), "test.db"),
			Blob: config.BlobConfig{Backend: "local", Local: config.BlobLocalConfig{Path: t.TempDir()}},
		},
		Duplicates: dup,
	}

	if embeddingBuildOpts(db.Driver, newEmbeddingResolver()).Audit == nil {
		t.Error("BuildOpts.Audit is nil; dedup decisions would not reach the audit log")
	}
	if got := embeddingBuildOpts(db.Driver, newEmbeddingResolver()).Duplicates; got != dup {
		t.Errorf("BuildOpts.Duplicates = %+v, want %+v", got, dup)
	}

	svc, cleanup, err := newService(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	p, err := svc.Pipes.Get("text.long")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range p.Steps {
		names = append(names, s.Name())
	}
	if !slices.Contains(names, "dedup") {
		t.Errorf("text.long steps %v: dedup not wired", names)
	}
}

// The CLI's service resolves stored pipelines as the daemon does, so
// `dpkms analyze --pipeline <stored>` is not refused at enqueue.
func TestNewServiceResolvesStoredPipeline(t *testing.T) {
	db := setupTestDB(t)
	prev := cfg
	t.Cleanup(func() { cfg = prev })
	cfg = &config.Config{
		Storage: config.StorageConfig{
			Type: "sqlite",
			Path: filepath.Join(filepath.Dir(db.ConfigPath), "test.db"),
			Blob: config.BlobConfig{Backend: "local", Local: config.BlobLocalConfig{Path: t.TempDir()}},
		},
	}
	now := time.Now().Truncate(time.Second)
	if err := db.Driver.Pipelines().Create(context.Background(), &storage.Pipeline{
		ID: "id-cli", Name: "my.cli", Steps: []storage.StepRef{{Name: "noop"}}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	svc, cleanup, err := newService(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	p, err := svc.Pipes.Get("my.cli")
	if err != nil || p.Signature == "" {
		t.Fatalf("stored pipeline does not resolve through the CLI registry: %v (sig %q)", err, p)
	}
	if err := svc.Queue.Enqueue(context.Background(), &storage.Job{ID: "j-cli", Type: "ingest:text", Pipeline: "my.cli", Payload: "x", Source: "t"}); err != nil {
		t.Fatalf("enqueue by stored name: %v", err)
	}
}
