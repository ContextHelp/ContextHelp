package steps

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// OfficeExtractor extracts text from Office documents using a DocumentProvider.
type OfficeExtractor struct {
	pipeline.BaseContract
	provider providers.DocumentProvider
}

// OfficeExtractorOption configures an OfficeExtractor.
type OfficeExtractorOption func(*OfficeExtractor)

// WithOfficeDocumentProvider sets the DocumentProvider for Office extraction.
func WithOfficeDocumentProvider(p providers.DocumentProvider) OfficeExtractorOption {
	return func(e *OfficeExtractor) { e.provider = p }
}

// NewOfficeExtractor creates an OfficeExtractor with optional configuration.
func NewOfficeExtractor(opts ...OfficeExtractorOption) *OfficeExtractor {
	e := &OfficeExtractor{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Binary:       true,
			Requires:     []string{},
			Produces:     []string{"RawContent", "Sections", "Metadata", "Graph"},
			Capabilities: []string{"document"},
		}),
		provider: providers.NewStubDocumentProvider(),
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

func (s *OfficeExtractor) Name() string { return "office_extractor" }

func (s *OfficeExtractor) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Subtype != "office" {
		return draft, nil
	}

	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	path, remove, err := officeFile(ctx, draft)
	if err != nil {
		return nil, fmt.Errorf("office_extractor: %w", err)
	}
	defer remove()

	// A failed extraction fails the step: RawContent still holds the file
	// bytes, and nothing downstream may index them.
	result, err := s.provider.ExtractOffice(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("office_extractor: %w", err)
	}

	draft.RawContent = result.FullText
	draft.Metadata["office_page_count"] = result.PageCount
	draft.Metadata["office_title"] = result.Title
	draft.Metadata["document_provider"] = s.provider.Name()

	for _, page := range result.Pages {
		draft.Sections = append(draft.Sections, storage.Section{
			Title:   fmt.Sprintf("Page %d", page.Number),
			Content: page.Content,
			Order:   len(draft.Sections),
			Metadata: map[string]any{
				"type":        "page",
				"page_number": page.Number,
			},
		})
	}

	// Emit canonical graph nodes when ID is set.
	if draft.ID == "" {
		return draft, nil
	}
	if draft.Graph == nil {
		draft.Graph = &storage.ObjectGraph{}
	}
	for _, page := range result.Pages {
		text := collapseWhitespace(page.Content)
		if text == "" {
			continue
		}
		emitLenient(draft, representation.Spec{
			Kind:     representation.ExtractedText,
			Label:    fmt.Sprintf("Page %d", page.Number),
			Content:  text,
			Anchor:   representation.Anchor{}.WithPage(clampNonNeg(page.Number)),
			Provider: s.provider.Name(),
			Model:    representation.ModelOf(s.provider),
			Extra:    map[string]any{"type": "page"},
		})
	}

	return draft, nil
}
