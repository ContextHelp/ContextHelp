package pipeline_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
)

// pngBytes is binary content that is not valid UTF-8.
var pngBytes = []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0xff, 0xfe, 0x00, 0x80, 0xc3, 0x28}

// mediaDraft is a draft whose original sits in the returned store. Source
// is a path that does not exist: nothing may open it.
func mediaDraft(t *testing.T, content []byte, fileName string) (*storage.KnowledgeObject, storage.BlobStore) {
	t.Helper()
	store, err := local.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	o, err := blob.PutOriginal(context.Background(), store, string(content), "image/png", fileName)
	if err != nil {
		t.Fatal(err)
	}
	draft := &storage.KnowledgeObject{ID: "obj-1", Source: filepath.Join(t.TempDir(), "gone", "user.png"), RawContent: string(content)}
	if err := blob.AttachOriginal(draft, o, ""); err != nil {
		t.Fatal(err)
	}
	return draft, store
}

// mediaStep runs fn as the only step of a run.
type mediaStep struct {
	pipeline.BaseContract
	fn func(context.Context, *storage.KnowledgeObject) error
}

func newMediaStep(fn func(context.Context, *storage.KnowledgeObject) error) mediaStep {
	return mediaStep{pipeline.NewBaseContract(pipeline.StepContract{Binary: true}), fn}
}
func (mediaStep) Name() string { return "media_step" }
func (s mediaStep) Run(ctx context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	return d, s.fn(ctx, d)
}

func runMedia(ctx context.Context, d *storage.KnowledgeObject, fn func(context.Context, *storage.KnowledgeObject) error) error {
	_, err := pipeline.RunSteps(ctx, &pipeline.Pipeline{Steps: []pipeline.PipelineStep{newMediaStep(fn)}}, d)
	return err
}

func TestMediaPathMaterialisesTheOriginalByteForByte(t *testing.T) {
	draft, store := mediaDraft(t, pngBytes, "user.png")
	// The draft no longer holds the bytes: only the blob store does.
	draft.RawContent = "extracted text"
	ctx := pipeline.WithBlobs(context.Background(), store)
	var path string
	err := runMedia(ctx, draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
		var err error
		if path, err = pipeline.MediaPath(ctx, d); err != nil {
			return err
		}
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, pngBytes) {
			t.Errorf("media bytes = %x, want %x", got, pngBytes)
		}
		if filepath.Ext(path) != ".png" {
			t.Errorf("path %s lost the extension", path)
		}
		if path == d.Source {
			t.Errorf("path is draft.Source")
		}
		if runtime.GOOS != "windows" {
			if fi, err := os.Stat(filepath.Dir(path)); err != nil || fi.Mode().Perm() != 0o700 {
				t.Errorf("dir mode = %v, %v; want 0700", fi, err)
			}
			if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
				t.Errorf("file mode = %v, %v; want 0600", fi, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("media dir outlived the run: %v", err)
	}
}

func TestMediaPathIsRemovedWhenTheRunFailsOrPanics(t *testing.T) {
	for name, fn := range map[string]func(string){
		"failure": func(string) {},
		"panic":   func(string) { panic("step blew up") },
	} {
		t.Run(name, func(t *testing.T) {
			draft, store := mediaDraft(t, pngBytes, "user.png")
			ctx := pipeline.WithBlobs(context.Background(), store)
			var path string
			func() {
				defer func() { _ = recover() }()
				_ = runMedia(ctx, draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
					var err error
					if path, err = pipeline.MediaPath(ctx, d); err != nil {
						t.Fatal(err)
					}
					fn(path)
					return errors.New("boom")
				})
			}()
			if path == "" {
				t.Fatal("step never ran")
			}
			if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("media dir outlived the %s: %v", name, err)
			}
		})
	}
}

func TestMediaPathWritesOnePerRun(t *testing.T) {
	draft, store := mediaDraft(t, pngBytes, "user.png")
	ctx := pipeline.WithBlobs(context.Background(), store)
	err := runMedia(ctx, draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
		a, err := pipeline.MediaPath(ctx, d)
		if err != nil {
			return err
		}
		b, err := pipeline.MediaPath(ctx, d)
		if err != nil {
			return err
		}
		if a != b {
			t.Errorf("two calls, two files: %s and %s", a, b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMediaPathFallsBackToTheDraftsOwnBytes(t *testing.T) {
	draft, _ := mediaDraft(t, pngBytes, "user.png")
	// No store in the run (a stateless worker): the draft still holds them.
	err := runMedia(context.Background(), draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
		p, err := pipeline.MediaPath(ctx, d)
		if err != nil {
			return err
		}
		if got, _ := os.ReadFile(p); !bytes.Equal(got, pngBytes) {
			t.Errorf("media bytes = %x", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMediaPathNeverHandsOverExtractedTextAsMedia(t *testing.T) {
	draft, _ := mediaDraft(t, pngBytes, "user.png")
	draft.RawContent = "text a previous step extracted"
	err := runMedia(context.Background(), draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
		_, err := pipeline.MediaPath(ctx, d)
		return err
	})
	var perm *pipeline.PermanentError
	if err == nil || !errors.As(err, &perm) {
		t.Fatalf("err = %v, want a permanent error", err)
	}
}

func TestMediaPathRefusesBytesThatMissTheirKey(t *testing.T) {
	draft, store := mediaDraft(t, pngBytes, "user.png")
	key, _ := blob.OriginalOf(draft)
	if err := store.Put(context.Background(), key.Key, strings.NewReader("tampered"), storage.BlobMeta{}); err != nil {
		t.Fatal(err)
	}
	ctx := pipeline.WithBlobs(context.Background(), store)
	err := runMedia(ctx, draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
		_, err := pipeline.MediaPath(ctx, d)
		return err
	})
	if err == nil {
		t.Fatal("tampered blob was accepted")
	}
}

func TestMediaPathOfTextDraftIsNoMedia(t *testing.T) {
	draft := &storage.KnowledgeObject{RawContent: "plain text", Source: "a.txt"}
	err := runMedia(context.Background(), draft, func(ctx context.Context, d *storage.KnowledgeObject) error {
		_, err := pipeline.MediaPath(ctx, d)
		return err
	})
	if !errors.Is(err, pipeline.ErrNoMedia) {
		t.Fatalf("err = %v, want ErrNoMedia", err)
	}
}

func TestMediaPathOutsideARunIsRefused(t *testing.T) {
	draft, _ := mediaDraft(t, pngBytes, "user.png")
	if _, err := pipeline.MediaPath(context.Background(), draft); !errors.Is(err, pipeline.ErrNoScratch) {
		t.Fatalf("err = %v", err)
	}
}
