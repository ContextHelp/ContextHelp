package steps

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestFileReaderKeepsSubmittedContent(t *testing.T) {
	draft := &storage.KnowledgeObject{Source: "/nonexistent/file.txt", RawContent: "hello world"}
	got, err := NewFileReader().Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.RawContent != "hello world" {
		t.Errorf("RawContent: got %q", got.RawContent)
	}
}

func TestFileReaderRequiresContent(t *testing.T) {
	_, err := NewFileReader().Run(context.Background(), &storage.KnowledgeObject{})
	if err == nil {
		t.Fatal("expected error for missing content")
	}
}
