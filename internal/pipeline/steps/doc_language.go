package steps

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MetaDocLanguage is the metadata key that holds the detected natural
// language of a document (a doclang code). It is not metadata.language,
// which names a programming language (language_detector).
const MetaDocLanguage = "doc_language"

// DocLanguage stores the language of the document's text in
// metadata.doc_language, the single source for the language of entity
// labels and of rederive counts (ADR-087 section 2). Deterministic: no
// model, so the daemon always runs it. The key is absent when the
// language is unknown (short, mixed or outside doclang's set).
type DocLanguage struct {
	pipeline.BaseContract
}

// NewDocLanguage creates a DocLanguage.
func NewDocLanguage() *DocLanguage {
	return &DocLanguage{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires: []string{"RawContent"},
			Produces: []string{"Metadata"},
		}),
	}
}

func (s *DocLanguage) Name() string { return "doc_language" }

func (s *DocLanguage) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if hasNoTranscript(draft) {
		delete(draft.Metadata, MetaDocLanguage)
		return draft, nil
	}
	lang := doclang.Detect(draft.RawContent)
	if !lang.Known() {
		// A value an earlier run stored for other text must not outlive it.
		delete(draft.Metadata, MetaDocLanguage)
		return draft, nil
	}
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}
	draft.Metadata[MetaDocLanguage] = lang.Code
	return draft, nil
}
