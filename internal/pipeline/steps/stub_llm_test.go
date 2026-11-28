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

// countingStub is the stub behind a wrapper: it counts Generate calls and
// exposes the stub it wraps, as the recording wrapper does.
type countingStub struct {
	providers.LLMProvider
	calls int
}

func (c *countingStub) Generate(ctx context.Context, p string) (string, error) {
	c.calls++
	return c.LLMProvider.Generate(ctx, p)
}

func (c *countingStub) Unwrap() providers.LLMProvider { return c.LLMProvider }

// runSkipsStub runs a step holding a wrapped stub and asserts it made no
// call and reported no unusable reply.
func runSkipsStub(t *testing.T, run func(llm providers.LLMProvider, ctx context.Context) error) {
	t.Helper()
	llm := &countingStub{LLMProvider: providers.NewStubLLMProvider()}
	ctx, rec := providers.WithCallRecorder(context.Background())
	if err := run(llm, ctx); err != nil {
		t.Fatal(err)
	}
	if llm.calls != 0 {
		t.Errorf("stub llm called %d times", llm.calls)
	}
	if err := rec.Err(); err != nil {
		t.Errorf("unusable reply reported: %v", err)
	}
}

func TestGraphExtractorSkipsStubLLM(t *testing.T) {
	runSkipsStub(t, func(llm providers.LLMProvider, ctx context.Context) error {
		got, err := NewGraphExtractorWithLLM(llm).Run(ctx, stubDraft())
		if err == nil && got.Graph != nil && (len(got.Graph.Nodes) > 0 || len(got.Graph.Edges) > 0) {
			t.Errorf("graph from stub: %+v", got.Graph)
		}
		return err
	})
}

func TestStructuredMetadataSkipsStubLLM(t *testing.T) {
	runSkipsStub(t, func(llm providers.LLMProvider, ctx context.Context) error {
		got, err := NewStructuredMetadataExtractorWithLLM(llm).Run(ctx, stubDraft())
		if err == nil && got.Metadata["metadata_status"] != enrichPending {
			t.Errorf("metadata_status = %v, want pending", got.Metadata["metadata_status"])
		}
		return err
	})
}

func TestEntityExtractorSkipsStubLLM(t *testing.T) {
	runSkipsStub(t, func(llm providers.LLMProvider, ctx context.Context) error {
		_, err := NewEntityExtractorWithLLM(llm).Run(ctx, stubDraft())
		return err
	})
}
