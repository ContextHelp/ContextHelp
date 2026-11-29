package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// WriteBack of a loaded config does not turn the built-in LLM defaults
// into values the file sets: reloaded, they are still defaults, so a
// backend that refuses Ollama's defaults still refuses them.
func TestWriteBack_KeepsLLMDefaultsDefaulted(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte("providers:\n  llm:\n    backend: openai-compatible\n"), 0o600))

	cfg, err := LoadWithOverrides("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	require.True(t, cfg.Providers.LLM.ModelDefaulted())
	require.True(t, cfg.Providers.LLM.EndpointDefaulted())

	require.NoError(t, WriteBack(cfg, path))
	assert.True(t, cfg.Providers.LLM.ModelDefaulted(), "WriteBack must not change the config it writes")
	assert.Equal(t, DefaultLLMModel, cfg.Providers.LLM.Model)

	again, err := LoadWithOverrides("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	assert.Equal(t, "openai-compatible", again.Providers.LLM.Backend)
	assert.True(t, again.Providers.LLM.ModelDefaulted(), "model")
	assert.True(t, again.Providers.LLM.EndpointDefaulted(), "endpoint")
}

// A value the operator set, even spelled like the default, is written.
func TestWriteBack_KeepsSetLLMValues(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte("providers:\n  llm:\n    model: llama3\n    endpoint: http://127.0.0.1:8080/v1\n"), 0o600))
	cfg, err := LoadWithOverrides("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	require.NoError(t, WriteBack(cfg, path))
	again, err := LoadWithOverrides("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	assert.False(t, again.Providers.LLM.ModelDefaulted())
	assert.Equal(t, "llama3", again.Providers.LLM.Model)
	assert.Equal(t, "http://127.0.0.1:8080/v1", again.Providers.LLM.Endpoint)
}

// Per-pipeline overrides carry no default of their own, and one that does
// is written without it.
func TestWriteBack_OverridesDropDefaults(t *testing.T) {
	cfg := &Config{}
	cfg.Pipelines.Overrides = map[string]PipelineOverride{
		"text.short": {Providers: map[string]ProviderBackendConfig{"llm": ProviderBackendConfig{Backend: "ollama"}.WithLLMDefaults()}},
	}
	out := withoutBuiltinDefaults(cfg)
	got := out.Pipelines.Overrides["text.short"].Providers["llm"]
	assert.Equal(t, ProviderBackendConfig{Backend: "ollama"}, got)
	assert.True(t, cfg.Pipelines.Overrides["text.short"].Providers["llm"].ModelDefaulted(), "input untouched")
}
