package steps

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// PDFExtractor extracts text from PDF documents using a DocumentProvider.
type PDFExtractor struct {
	pipeline.BaseContract
	provider providers.DocumentProvider
}

// PDFExtractorOption configures a PDFExtractor.
type PDFExtractorOption func(*PDFExtractor)

// WithDocumentProvider sets the DocumentProvider for PDF extraction.
func WithDocumentProvider(p providers.DocumentProvider) PDFExtractorOption {
	return func(e *PDFExtractor) { e.provider = p }
}

// NewPDFExtractor creates a PDFExtractor with optional configuration.
func NewPDFExtractor(opts ...PDFExtractorOption) *PDFExtractor {
	e := &PDFExtractor{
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

func (s *PDFExtractor) Name() string { return "pdf_extractor" }

func (s *PDFExtractor) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Subtype != subtypePDF {
		return draft, nil
	}

	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	path, remove, err := pdfFile(ctx, draft)
	if err != nil {
		return nil, fmt.Errorf("pdf_extractor: %w", err)
	}
	defer remove()

	result, err := s.provider.ExtractPDF(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("pdf_extractor: %w", err)
	}

	draft.RawContent = result.FullText
	draft.Metadata["pdf_page_count"] = result.PageCount
	draft.Metadata["pdf_title"] = result.Title
	draft.Metadata["pdf_author"] = result.Author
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
