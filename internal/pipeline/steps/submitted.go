package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Providers that read a file get one the server wrote from the submitted
// bytes, never the draft's source.

var (
	errNoDocument = errors.New("no document content was submitted")
	errNoMedia    = errors.New("no audio or video content was submitted")
)

// officeExts are the extensions an office file keeps from the source's
// label: document providers choose a parser by them.
var officeExts = []string{".docx", ".doc", ".pptx", ".xlsx"}

// pdfFile writes the draft's PDF to a private temp file.
func pdfFile(ctx context.Context, draft *storage.KnowledgeObject) (string, func(), error) {
	return documentFile(ctx, draft, ".pdf")
}

// officeFile writes the draft's office document to a private temp file.
func officeFile(ctx context.Context, draft *storage.KnowledgeObject) (string, func(), error) {
	ext := strings.ToLower(filepath.Ext(draft.Source))
	if !slices.Contains(officeExts, ext) {
		ext = officeExts[0]
	}
	return documentFile(ctx, draft, ext)
}

func documentFile(ctx context.Context, draft *storage.KnowledgeObject, ext string) (string, func(), error) {
	content := pipeline.ContentBytes(draft)
	if content == "" {
		return "", nil, pipeline.Permanent(errNoDocument)
	}
	return submittedFile(ctx, content, ext)
}

// mediaFile writes the draft's audio or video to a private temp file: the
// content as it is now when that is media (a fetch brought it), else what
// the run started with (a step has since replaced it with text). Anything
// that is not a media container is refused: ffmpeg and speech tools follow
// the references a playlist or script holds.
func mediaFile(ctx context.Context, draft *storage.KnowledgeObject) (string, func(), error) {
	for _, content := range []string{pipeline.ContentBytes(draft), pipeline.Submitted(ctx)} {
		if ext := mediaExt(content); ext != "" {
			return submittedFile(ctx, content, ext)
		}
	}
	return "", nil, pipeline.Permanent(errNoMedia)
}

// submittedFile writes content to a file only this user can read, in a
// directory of its own under the run's scratch root (a temp directory
// outside a run). The returned func removes both.
func submittedFile(ctx context.Context, content, ext string) (string, func(), error) {
	dir, err := pipeline.ScratchDir(ctx, "ctxt-input-*")
	if errors.Is(err, pipeline.ErrNoScratch) {
		dir, err = os.MkdirTemp("", "ctxt-input-*")
	}
	if err != nil {
		return "", nil, fmt.Errorf("submitted content: %w", err)
	}
	remove := func() { _ = os.RemoveAll(dir) }
	path, err := filepath.Abs(filepath.Join(dir, "input"+ext))
	if err == nil {
		err = os.WriteFile(path, []byte(content), 0o600)
	}
	if err != nil {
		remove()
		return "", nil, fmt.Errorf("submitted content: %w", err)
	}
	return path, remove, nil
}

// mediaExt is the extension of the audio or video container data starts
// as, "" when it is none.
func mediaExt(data string) string {
	c, _ := providers.SniffMedia(strings.NewReader(data), int64(len(data)))
	return c.Ext
}
