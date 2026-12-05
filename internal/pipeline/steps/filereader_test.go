package steps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestFileReaderReadsTheStoredOriginal(t *testing.T) {
	// Source names a file that does not exist: it is a label, never opened.
	draft := &storage.KnowledgeObject{Source: filepath.Join(t.TempDir(), "gone", "notes.bin")}
	ctx := storedMediaCtx(t, draft, "hello world", "notes.bin")
	got, err := NewFileReader().Run(ctx, draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.RawContent != "hello world" {
		t.Errorf("RawContent: got %q", got.RawContent)
	}
	if got.Metadata["file_size_bytes"] != int64(11) {
		t.Errorf("file_size_bytes: got %v", got.Metadata["file_size_bytes"])
	}
	if got.Metadata["file_name"] != "notes.bin" {
		t.Errorf("file_name: got %v", got.Metadata["file_name"])
	}
}

func TestFileReaderKeepsContentItAlreadyHas(t *testing.T) {
	draft := &storage.KnowledgeObject{RawContent: "already here"}
	got, err := NewFileReader().Run(context.Background(), draft)
	if err != nil || got.RawContent != "already here" {
		t.Fatalf("got %q, %v", got.RawContent, err)
	}
}

func TestFileReaderRejectsOversized(t *testing.T) {
	draft := &storage.KnowledgeObject{Source: "/x/big.bin"}
	ctx := storedMediaCtx(t, draft, string(make([]byte, 100)), "big.bin")
	if _, err := NewFileReader(WithMaxFileSize(50)).Run(ctx, draft); err == nil {
		t.Fatal("expected error for oversized file")
	}
}

// With no content and no stored original there is nothing to read; a file
// at draft.Source is not a fallback.
func TestFileReaderNeverFallsBackToSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trap.txt")
	if err := os.WriteFile(path, []byte("sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, source := range map[string]string{"real file": path, "no source": "", "missing file": "/nonexistent/file.txt"} {
		t.Run(name, func(t *testing.T) {
			ctx, scratch := pipeline.WithScratch(context.Background())
			defer scratch.Cleanup(nil)
			got, err := NewFileReader().Run(ctx, &storage.KnowledgeObject{Source: source})
			var perm *pipeline.PermanentError
			if err == nil || !errors.As(err, &perm) {
				t.Fatalf("err = %v, want a permanent error", err)
			}
			if got != nil {
				t.Errorf("RawContent = %q", got.RawContent)
			}
		})
	}
}
