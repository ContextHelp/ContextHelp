package builtins

import (
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
)

// LLMUse is the LLM role of a built-in pipeline as config resolves it.
type LLMUse struct {
	// Steps are the pipeline's steps, in order, after its skip_steps and
	// insert_steps.
	Steps []string
	// LLMSteps are the built-in ones among them that declare the llm
	// resource.
	LLMSteps []string
	// Config is the llm config they are built with: providers.llm with
	// the pipeline's provider override over it.
	Config config.ProviderBackendConfig
}

// PipelineLLM is the LLM role of the built-in pipeline name (bare) under
// the providers config base and the pipelines config pipes, as the
// registry build resolves it (ConfiguredRegistryWithPipelineOverrides),
// read from config alone: no provider is built or probed and nothing is
// logged. An installed step declares nothing and is not listed. ok is
// false for a name that is not a built-in or whose override is invalid.
func PipelineLLM(name string, base config.ProvidersConfig, pipes config.PipelinesConfig, dups config.DuplicatesConfig, access string) (LLMUse, bool) {
	d, ok := defs[name]
	if !ok {
		return LLMUse{}, false
	}
	override, hasOverride := pipes.Overrides[name]
	specs, err := definitionSpecs(name, d, dups, access, override, hasOverride)
	if err != nil {
		return LLMUse{}, false
	}
	use := LLMUse{Config: base.LLM}
	if bc, ok := override.Providers["llm"]; ok {
		use.Config = use.Config.Overlay(bc)
	}
	for _, s := range specs {
		use.Steps = append(use.Steps, s.name)
		step, ok := zeroStep(s.name)
		if ok && slices.Contains(step.Contract().Resources, pipeline.ResourceLLM) {
			use.LLMSteps = append(use.LLMSteps, s.name)
		}
	}
	return use, true
}
