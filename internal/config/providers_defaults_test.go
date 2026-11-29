package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every role defaults to "auto", which means local; the LLM and vision
// roles carry a local default model.
func TestLoad_ProviderDefaultsAreLocal(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	cfg, err := Load("ctxt", "")
	require.NoError(t, err)

	p := cfg.Providers
	for name, backend := range map[string]string{
		"video": p.Video.Backend, "document": p.Document.Backend, "ocr": p.OCR.Backend,
		"transcription": p.Transcription.Backend, "vision": p.Vision.Backend,
		"diarization": p.Diarization.Backend, "llm": p.LLM.Backend,
	} {
		assert.Equal(t, "auto", backend, "providers.%s.backend", name)
	}
	assert.Equal(t, "qwen2.5vl:7b", p.Vision.Model)
	assert.Equal(t, DefaultVisionModel, p.Vision.Model)
	assert.Equal(t, DefaultLLMModel, p.LLM.Model)
	assert.Equal(t, "http://localhost:11434", p.Vision.Endpoint)
	assert.Equal(t, "http://localhost:11434", p.LLM.Endpoint)
}

// Load tells an LLM model or endpoint a layer set from the built-in
// default it filled in, so a backend that is not Ollama can refuse
// Ollama's defaults.
func TestLoad_LLMDefaultsAreMarked(t *testing.T) {
	load := func(t *testing.T, file string, overrides map[string]any) ProviderBackendConfig {
		t.Helper()
		home := hermeticHome(t)
		withChdir(t, home)
		var paths []string
		if file != "" {
			path := filepath.Join(t.TempDir(), "dpkms.yaml")
			require.NoError(t, os.WriteFile(path, []byte(file), 0o644))
			paths = []string{path}
		}
		cfg, err := LoadWithOverrides("dpkms", "", paths, overrides)
		require.NoError(t, err)
		return cfg.Providers.LLM
	}

	t.Run("nothing set", func(t *testing.T) {
		llm := load(t, "", nil)
		assert.Equal(t, DefaultLLMModel, llm.Model)
		assert.Equal(t, "http://localhost:11434", llm.Endpoint)
		assert.True(t, llm.ModelDefaulted(), "model")
		assert.True(t, llm.EndpointDefaulted(), "endpoint")
	})
	t.Run("file names only the backend", func(t *testing.T) {
		llm := load(t, "providers:\n  llm:\n    backend: openai-compatible\n", nil)
		assert.Equal(t, "openai-compatible", llm.Backend)
		assert.True(t, llm.ModelDefaulted(), "model")
		assert.True(t, llm.EndpointDefaulted(), "endpoint")
	})
	t.Run("file sets them", func(t *testing.T) {
		llm := load(t, "providers:\n  llm:\n    endpoint: http://127.0.0.1:8080/v1\n    model: llama3\n", nil)
		assert.Equal(t, "http://127.0.0.1:8080/v1", llm.Endpoint)
		assert.Equal(t, "llama3", llm.Model)
		assert.False(t, llm.ModelDefaulted(), "model written as the default value is still set")
		assert.False(t, llm.EndpointDefaulted(), "endpoint")
	})
	t.Run("file sets the default endpoint value", func(t *testing.T) {
		llm := load(t, "providers:\n  llm:\n    endpoint: http://localhost:11434\n", nil)
		assert.False(t, llm.EndpointDefaulted())
		assert.True(t, llm.ModelDefaulted())
	})
	t.Run("-c override sets them", func(t *testing.T) {
		llm := load(t, "", map[string]any{"providers": map[string]any{"llm": map[string]any{
			"endpoint": "http://127.0.0.1:8080/v1", "model": "mlx-community/m",
		}}})
		assert.Equal(t, "http://127.0.0.1:8080/v1", llm.Endpoint)
		assert.False(t, llm.ModelDefaulted(), "model")
		assert.False(t, llm.EndpointDefaulted(), "endpoint")
	})
	t.Run("env sets them", func(t *testing.T) {
		t.Setenv("CH_PROVIDERS.LLM.ENDPOINT", "http://127.0.0.1:8080/v1")
		t.Setenv("CH_PROVIDERS.LLM.MODEL", "mlx-community/m")
		llm := load(t, "", nil)
		assert.Equal(t, "http://127.0.0.1:8080/v1", llm.Endpoint)
		assert.Equal(t, "mlx-community/m", llm.Model)
		assert.False(t, llm.ModelDefaulted(), "model")
		assert.False(t, llm.EndpointDefaulted(), "endpoint")
	})
	t.Run("built by hand", func(t *testing.T) {
		llm := ProviderBackendConfig{Backend: "openai-compatible", Endpoint: "http://localhost:11434", Model: DefaultLLMModel}
		assert.False(t, llm.ModelDefaulted())
		assert.False(t, llm.EndpointDefaulted())
	})
}
