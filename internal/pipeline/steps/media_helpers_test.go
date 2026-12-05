package steps

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
)

// testMedia is binary content: the bytes a captured media file arrives as.
const testMedia = "\xff\xfe\x00media\x80"

// withMedia gives draft the binary content a media step reads through
// pipeline.MediaPath, and returns it. draft.Source stays whatever the test
// set: a label, never a file.
func withMedia(draft *storage.KnowledgeObject) *storage.KnowledgeObject {
	draft.RawContent = testMedia
	return draft
}

// mediaCtx is a run's context (scratch scope included, removed when the
// test ends) for a draft holding media; it gives draft the media too.
func mediaCtx(t *testing.T, draft *storage.KnowledgeObject) context.Context {
	t.Helper()
	withMedia(draft)
	ctx, scratch := pipeline.WithScratch(context.Background())
	t.Cleanup(func() { scratch.Cleanup(nil) })
	return ctx
}

// storedMediaCtx stores content as draft's original in a fresh blob store
// and returns the run's context with that store, scratch scope included.
// The draft keeps no content of its own: only the store holds the bytes.
func storedMediaCtx(t *testing.T, draft *storage.KnowledgeObject, content, fileName string) context.Context {
	t.Helper()
	store, err := local.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o, err := blob.PutOriginal(context.Background(), store, content, "application/octet-stream", fileName)
	if err != nil {
		t.Fatal(err)
	}
	if draft.ID == "" {
		draft.ID = "obj-stored"
	}
	if err := blob.AttachOriginal(draft, o, ""); err != nil {
		t.Fatal(err)
	}
	draft.RawContent = ""
	ctx, scratch := pipeline.WithScratch(pipeline.WithBlobs(context.Background(), store))
	t.Cleanup(func() { scratch.Cleanup(nil) })
	return ctx
}

// scratchCtx is a run's context (scratch scope included, removed when the
// test ends) for a draft that already holds its media.
func scratchCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, scratch := pipeline.WithScratch(context.Background())
	t.Cleanup(func() { scratch.Cleanup(nil) })
	return ctx
}
