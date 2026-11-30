package builtins

import (
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
)

// Provider roles whose calls a built-in step makes, as PipelineProviders
// reports them.
const (
	RoleLLM           = "llm"
	RoleVision        = "vision"
	RoleSummarization = "summarization"
)

// RoleUse is one provider role of a built-in pipeline as config resolves
// it: the steps that call it and the config they are built with.
type RoleUse struct {
	// Role is RoleLLM, RoleVision or RoleSummarization.
	Role string
	// Steps are the built-in steps that call the role, in order.
	Steps []string
	// Config is the role's config: providers.<role> with the pipeline's
	// provider override over it.
	Config config.ProviderBackendConfig
}

// PipelineUse is what a built-in pipeline's steps call, as config
// resolves it.
type PipelineUse struct {
	// Steps are the pipeline's steps, in order, after its skip_steps and
	// insert_steps.
	Steps []string
	// Roles are the llm, vision and summarization roles, in that order,
	// each with the steps that call it; a role no step calls is left out.
	Roles []RoleUse
	// EmbeddingSteps are the built-in steps that declare the embedding
	// resource. Their provider is not per pipeline: each registered
	// embedding model's entry decides it.
	EmbeddingSteps []string
	// Installed are the steps that are not built in (installed steps,
	// inserted by insert_steps): they run out of process and declare
	// nothing.
	Installed []string
}

// Role is the use of role, and whether a step calls it.
func (u PipelineUse) Role(role string) (RoleUse, bool) {
	for _, r := range u.Roles {
		if r.Role == role {
			return r, true
		}
	}
	return RoleUse{}, false
}

// roleCalls reports whether a step whose contract is c calls role: it
// declares the role's resource (llm, vision) or, for summarization, which
// has no resource, the summarization capability.
func roleCalls(c pipeline.StepContract, role string) bool {
	switch role {
	case RoleLLM:
		return slices.Contains(c.Resources, pipeline.ResourceLLM)
	case RoleVision:
		return slices.Contains(c.Resources, pipeline.ResourceVision)
	case RoleSummarization:
		return slices.Contains(c.Capabilities, RoleSummarization)
	}
	return false
}

// PipelineProviders is what the built-in pipeline name (bare) calls under
// the providers config base and the pipelines config pipes, as the
// registry build resolves it (ConfiguredRegistryWithPipelineOverrides),
// read from config alone: no provider is built or probed and nothing is
// logged. ok is false for a name that is not a built-in or whose override
// is invalid.
func PipelineProviders(name string, base config.ProvidersConfig, pipes config.PipelinesConfig, dups config.DuplicatesConfig, access string) (PipelineUse, bool) {
	d, ok := defs[name]
	if !ok {
		return PipelineUse{}, false
	}
	override, hasOverride := pipes.Overrides[name]
	specs, err := definitionSpecs(name, d, dups, access, override, hasOverride)
	if err != nil {
		return PipelineUse{}, false
	}
	roles := []RoleUse{
		{Role: RoleLLM, Config: base.LLM},
		{Role: RoleVision, Config: base.Vision},
		{Role: RoleSummarization, Config: base.Summarization},
	}
	var use PipelineUse
	for _, s := range specs {
		use.Steps = append(use.Steps, s.name)
		if !IsStepName(s.name) {
			use.Installed = append(use.Installed, s.name)
			continue
		}
		step, ok := zeroStep(s.name)
		if !ok {
			continue
		}
		c := step.Contract()
		if slices.Contains(c.Resources, pipeline.ResourceEmbedding) {
			use.EmbeddingSteps = append(use.EmbeddingSteps, s.name)
		}
		for i := range roles {
			if roleCalls(c, roles[i].Role) {
				roles[i].Steps = append(roles[i].Steps, s.name)
			}
		}
	}
	for _, r := range roles {
		if len(r.Steps) == 0 {
			continue
		}
		if bc, ok := override.Providers[r.Role]; ok {
			r.Config = r.Config.Overlay(bc)
		}
		use.Roles = append(use.Roles, r)
	}
	return use, true
}
