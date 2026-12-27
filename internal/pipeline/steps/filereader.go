package steps

import (
	"context"
	"errors"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// FileReader requires the draft to hold the file's content. Whoever
// captures a file (a watcher, the CLI) reads it and submits its bytes:
// the source names where they came from and is never opened.
type FileReader struct {
	pipeline.BaseContract
}

func NewFileReader() *FileReader {
	return &FileReader{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Binary:       true,
			Requires:     []string{"RawContent"},
			Produces:     []string{"RawContent", "Metadata"},
			Capabilities: []string{"io"},
		}),
	}
}

func (s *FileReader) Name() string { return "file_reader" }

func (s *FileReader) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.RawContent == "" {
		return nil, pipeline.Permanent(errors.New("file_reader: no content was submitted"))
	}
	return draft, nil
}
