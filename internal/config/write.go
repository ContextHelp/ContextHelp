package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// WriteBack marshals the whole of cfg to YAML and atomically writes it to
// path (writes <path>.tmp, then renames).
//
// A loaded Config is the merge of every layer (cascade files, -c overlays,
// env values, defaults), so WriteBack of one copies all of them into path.
// Commands that change one setting edit the target file's own layer with
// [EditLayer] instead. Loading config never writes a file.
//
// A built-in LLM default no layer set (ModelDefaulted, EndpointDefaulted)
// is left out, so the file does not turn it into a value the operator set.
func WriteBack(cfg *Config, path string) error {
	data, err := yaml.Marshal(withoutBuiltinDefaults(cfg))
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return fmt.Errorf("config: write tmp: %w", err)
	}

	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("config: rename: %w", err)
	}

	return nil
}

// withoutBuiltinDefaults is a copy of cfg with each provider model and
// endpoint that holds a built-in default cleared: providers.llm and every
// per-pipeline provider override. cfg is not changed.
func withoutBuiltinDefaults(cfg *Config) *Config {
	out := *cfg
	out.Providers.LLM = out.Providers.LLM.withoutDefaults()
	if len(cfg.Pipelines.Overrides) > 0 {
		overrides := make(map[string]PipelineOverride, len(cfg.Pipelines.Overrides))
		for name, o := range cfg.Pipelines.Overrides {
			if len(o.Providers) > 0 {
				providers := make(map[string]ProviderBackendConfig, len(o.Providers))
				for role, b := range o.Providers {
					providers[role] = b.withoutDefaults()
				}
				o.Providers = providers
			}
			overrides[name] = o
		}
		out.Pipelines.Overrides = overrides
	}
	return &out
}
