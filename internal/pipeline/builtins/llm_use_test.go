package builtins

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
)

// PipelineLLM reads, from config alone, which steps of a built-in
// pipeline call the LLM role and the config they are built with: the
// global one, or the pipeline's override over it.
func TestPipelineLLM(t *testing.T) {
	base := config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "m"}}
	pipes := config.PipelinesConfig{Overrides: map[string]config.PipelineOverride{
		pipeline.TextLong:  {Providers: map[string]config.ProviderBackendConfig{"llm": {Backend: "openai", Model: "gpt-x"}}},
		pipeline.TextShort: {SkipSteps: []string{"tagger"}},
	}}

	long, ok := PipelineLLM(pipeline.TextLong, base, pipes, config.DuplicatesConfig{}, "")
	if !ok || len(long.LLMSteps) == 0 {
		t.Fatalf("text.long: %+v, %v; want its llm steps", long, ok)
	}
	if long.Config.Backend != "openai" || long.Config.Model != "gpt-x" {
		t.Errorf("text.long llm = %+v, want the override", long.Config)
	}

	short, ok := PipelineLLM(pipeline.TextShort, base, pipes, config.DuplicatesConfig{}, "")
	if !ok {
		t.Fatal("text.short not resolved")
	}
	if short.Config.Backend != "ollama" {
		t.Errorf("text.short llm = %+v, want the global config", short.Config)
	}
	for _, s := range short.LLMSteps {
		if s == "tagger" {
			t.Error("skip_steps tagger still listed")
		}
	}
	if len(short.LLMSteps) == 0 {
		t.Error("text.short: other llm steps expected")
	}

	if _, ok := PipelineLLM("no.such.pipeline", base, pipes, config.DuplicatesConfig{}, ""); ok {
		t.Error("an unknown pipeline resolves")
	}
}
