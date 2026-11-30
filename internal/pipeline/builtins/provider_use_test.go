package builtins

import (
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
)

// PipelineProviders reads, from config alone, which steps of a built-in
// pipeline call the LLM role and the config they are built with: the
// global one, or the pipeline's override over it.
func TestPipelineProvidersLLM(t *testing.T) {
	base := config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "m"}}
	pipes := config.PipelinesConfig{Overrides: map[string]config.PipelineOverride{
		pipeline.TextLong:  {Providers: map[string]config.ProviderBackendConfig{"llm": {Backend: "openai", Model: "gpt-x"}}},
		pipeline.TextShort: {SkipSteps: []string{"tagger"}},
	}}

	long, ok := PipelineProviders(pipeline.TextLong, base, pipes, config.DuplicatesConfig{}, "")
	llm, has := long.Role(RoleLLM)
	if !ok || !has || len(llm.Steps) == 0 {
		t.Fatalf("text.long: %+v, %v; want its llm steps", long, ok)
	}
	if llm.Config.Backend != "openai" || llm.Config.Model != "gpt-x" {
		t.Errorf("text.long llm = %+v, want the override", llm.Config)
	}

	short, ok := PipelineProviders(pipeline.TextShort, base, pipes, config.DuplicatesConfig{}, "")
	if !ok {
		t.Fatal("text.short not resolved")
	}
	llm, has = short.Role(RoleLLM)
	if !has || llm.Config.Backend != "ollama" {
		t.Errorf("text.short llm = %+v, want the global config", llm)
	}
	if slices.Contains(llm.Steps, "tagger") {
		t.Error("skip_steps tagger still listed")
	}
	if len(llm.Steps) == 0 {
		t.Error("text.short: other llm steps expected")
	}

	if _, ok := PipelineProviders("no.such.pipeline", base, pipes, config.DuplicatesConfig{}, ""); ok {
		t.Error("an unknown pipeline resolves")
	}
}

// The vision role is read as the llm one: the steps that declare it, and
// providers.vision with the pipeline's override over it. A pipeline with
// no vision step lists no vision role.
func TestPipelineProvidersVision(t *testing.T) {
	base := config.ProvidersConfig{Vision: config.ProviderBackendConfig{Backend: "ollama", Model: "llava"}}
	pipes := config.PipelinesConfig{Overrides: map[string]config.PipelineOverride{
		"image.analysis": {Providers: map[string]config.ProviderBackendConfig{"vision": {Backend: "gemini", Model: "gemini-v"}}},
	}}
	img, ok := PipelineProviders("image.analysis", base, pipes, config.DuplicatesConfig{}, "")
	v, has := img.Role(RoleVision)
	if !ok || !has || !slices.Equal(v.Steps, []string{"vision_analyzer"}) {
		t.Fatalf("image.analysis vision = %+v (%v); want vision_analyzer", v, has)
	}
	if v.Config.Backend != "gemini" || v.Config.Model != "gemini-v" {
		t.Errorf("image.analysis vision = %+v, want the override", v.Config)
	}
	short, _ := PipelineProviders(pipeline.TextShort, base, pipes, config.DuplicatesConfig{}, "")
	if _, has := short.Role(RoleVision); has {
		t.Error("text.short lists a vision role")
	}
}

// The embedding step is listed apart, its provider being the embedding
// registry's; an inserted step that is not built in is listed installed.
func TestPipelineProvidersEmbeddingAndInstalled(t *testing.T) {
	pipes := config.PipelinesConfig{Overrides: map[string]config.PipelineOverride{
		pipeline.TextShort: {InsertSteps: []config.StepInsert{{Step: "marker_step"}}},
	}}
	short, ok := PipelineProviders(pipeline.TextShort, config.ProvidersConfig{}, pipes, config.DuplicatesConfig{}, "")
	if !ok {
		t.Fatal("text.short not resolved")
	}
	if !slices.Equal(short.EmbeddingSteps, []string{"embedding"}) {
		t.Errorf("embedding steps = %v", short.EmbeddingSteps)
	}
	if !slices.Equal(short.Installed, []string{"marker_step"}) {
		t.Errorf("installed = %v, want marker_step", short.Installed)
	}
	long, _ := PipelineProviders(pipeline.TextLong, config.ProvidersConfig{}, pipes, config.DuplicatesConfig{}, "")
	if len(long.Installed) != 0 {
		t.Errorf("text.long installed = %v, want none", long.Installed)
	}
}
