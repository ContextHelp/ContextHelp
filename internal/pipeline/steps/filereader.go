package steps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

type FileReader struct {
	pipeline.BaseContract
	maxFileSize int64 // bytes; 0 means no limit
}

type FileReaderOption func(*FileReader)

func WithMaxFileSize(max int64) FileReaderOption {
	return func(fr *FileReader) { fr.maxFileSize = max }
}

func NewFileReader(opts ...FileReaderOption) *FileReader {
	fr := &FileReader{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Binary:       true,
			Requires:     []string{"Source"},
			Produces:     []string{"RawContent", "Metadata"},
			Capabilities: []string{"io"},
		}),
		maxFileSize: 50 * 1024 * 1024, // default 50MB
	}
	for _, opt := range opts {
		opt(fr)
	}
	return fr
}

func (s *FileReader) Name() string { return "file_reader" }

// Run fills RawContent from the draft's media when the draft has no
// content of its own: the stored original, read through pipeline.MediaPath.
// draft.Source is the human-readable origin and is never opened.
func (s *FileReader) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.RawContent != "" {
		return draft, nil
	}

	path, err := pipeline.MediaPath(ctx, draft)
	if errors.Is(err, pipeline.ErrNoMedia) {
		return nil, pipeline.Permanent(fmt.Errorf("file_reader: no content and no stored original"))
	}
	if err != nil {
		return nil, fmt.Errorf("file_reader: %w", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("file_reader: %w", err)
	}

	if s.maxFileSize > 0 && info.Size() > s.maxFileSize {
		return nil, fmt.Errorf("file_reader: file size %d exceeds limit %d", info.Size(), s.maxFileSize)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("file_reader: %w", err)
	}

	draft.RawContent = string(data)
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}
	draft.Metadata["file_size_bytes"] = info.Size()
	draft.Metadata["file_name"] = originalName(draft)

	return draft, nil
}

// originalName is the name the file came with: the original's recorded
// file name, else the last segment of the source label.
func originalName(draft *storage.KnowledgeObject) string {
	if o, ok := blob.OriginalOf(draft); ok && o.FileName != "" {
		return o.FileName
	}
	return filepath.Base(strings.ReplaceAll(draft.Source, `\`, "/"))
}
