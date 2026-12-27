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
	at := func(off int, magic string) bool {
		return len(data) >= off+len(magic) && data[off:off+len(magic)] == magic
	}
	switch {
	case at(0, "RIFF") && at(8, "WAVE"):
		return ".wav"
	case at(0, "RIFF") && at(8, "AVI "):
		return ".avi"
	case at(0, "OggS"):
		return ".ogg"
	case at(0, "fLaC"):
		return ".flac"
	case at(0, "\x1a\x45\xdf\xa3"):
		return ".mkv" // Matroska and WebM
	case slices.ContainsFunc([]string{"ftyp", "moov", "mdat", "wide", "free", "skip"},
		func(box string) bool { return at(4, box) }):
		return ".mp4" // MP4, M4A, QuickTime
	case at(0, "ID3"):
		// The tag is skipped when the format is probed: what follows it
		// decides.
		rest := afterID3(data)
		if strings.HasPrefix(rest, "fLaC") {
			return ".flac"
		}
		if isMPEGFrame(rest) {
			return ".mp3"
		}
	case isMPEGFrame(data):
		return ".mp3"
	}
	return ""
}

// isMPEGFrame reports whether data starts with an MPEG audio (or ADTS)
// frame sync.
func isMPEGFrame(data string) bool {
	return len(data) >= 4 && data[0] == 0xff && data[1]&0xe0 == 0xe0
}

// afterID3 is data past its ID3v2 tag and any padding, "" when the tag
// runs past the end.
func afterID3(data string) string {
	const header = 10
	if len(data) < header {
		return ""
	}
	size := 0
	for _, b := range []byte(data[6:header]) {
		size = size<<7 | int(b&0x7f)
	}
	if size > len(data)-header {
		return ""
	}
	return strings.TrimLeft(data[header+size:], "\x00")
}
