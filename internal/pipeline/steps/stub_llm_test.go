package steps

import (
	"context"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func stubDraft() *storage.KnowledgeObject {
	return &storage.KnowledgeObject{
		RawContent: strings.Repeat("Alpha beta gamma delta epsilon zeta eta theta. ", 12),
	}
}

func TestSectionerSkipsStubLLM(t *testing.T) {
	got, err := NewSectionerWithLLM(providers.NewStubLLMProvider()).Run(context.Background(), stubDraft())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got.Sections {
		if v, ok := s.Metadata["summary"]; ok {
			t.Errorf("stub summary stored: %v", v)
		}
	}
}

func TestTaggerSkipsStubLLM(t *testing.T) {
	got, err := NewTaggerWithLLM(providers.NewStubLLMProvider()).Run(context.Background(), stubDraft())
	if err != nil {
		t.Fatal(err)
	}
	for _, tag := range got.Tags {
		if tag.Source == "llm" || strings.Contains(tag.Label, "stub") {
			t.Errorf("stub tag stored: %+v", tag)
		}
	}
}

func TestGraphAndMetadataSkipStubLLM(t *testing.T) {
	stub := providers.NewStubLLMProvider()
	g, err := NewGraphExtractorWithLLM(stub).Run(context.Background(), stubDraft())
	if err != nil {
		t.Fatal(err)
	}
	if g.Graph != nil && (len(g.Graph.Nodes) > 0 || len(g.Graph.Edges) > 0) {
		t.Errorf("graph from stub: %+v", g.Graph)
	}
	m, err := NewStructuredMetadataExtractorWithLLM(stub).Run(context.Background(), stubDraft())
	if err != nil {
		t.Fatal(err)
	}
	if m.Metadata["metadata_status"] != enrichPending {
		t.Errorf("metadata_status = %v, want pending", m.Metadata["metadata_status"])
	}
}
