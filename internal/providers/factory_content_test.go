package providers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

func contentFactory(cfg config.ProvidersConfig) *Factory { return NewFactory(cfg, nil) }

// An unset providers.content serves content generation with the llm
// provider; a stub llm means no usable provider.
func TestFactoryContent_FallsBackToLLM(t *testing.T) {
	f := contentFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "stub"}})
	cp := f.Content()
	assert.False(t, cp.Usable(), "stub llm is not usable")
	assert.False(t, cp.Hosted)

	f = contentFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "m"}})
	cp = f.Content()
	assert.True(t, cp.Usable())
	assert.False(t, cp.Hosted, "the default Ollama endpoint is this machine")
	assert.Equal(t, "ollama", cp.LLM.Name())
}

// The content block names its own backend; the egress rule rides along.
func TestFactoryContent_OwnBackendAndEgress(t *testing.T) {
	f := contentFactory(config.ProvidersConfig{
		LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "m"},
		Content: config.ContentProviderConfig{
			Backend: "stub",
			Egress:  config.ContentEgressConfig{AllowClasses: []string{"personal"}, AllowEncrypted: true},
		},
	})
	cp := f.Content()
	assert.False(t, cp.Usable(), "content stub wins over a usable llm")
	assert.Equal(t, []string{"personal"}, cp.AllowClasses)
	assert.True(t, cp.AllowEncrypted)
}

// Hosted means a third party sees the text: a vendor API, or an
// endpoint that is neither loopback, private, nor a declared local host.
func TestFactoryContent_HostedClassification(t *testing.T) {
	cases := []struct {
		name   string
		cfg    config.ContentProviderConfig
		hosts  []string
		hosted bool
	}{
		{"anthropic", config.ContentProviderConfig{Backend: "anthropic"}, nil, true},
		{"openai", config.ContentProviderConfig{Backend: "openai"}, nil, true},
		{"ollama default", config.ContentProviderConfig{Backend: "ollama", Model: "m"}, nil, false},
		{"ollama loopback", config.ContentProviderConfig{Backend: "ollama", Model: "m", Endpoint: "http://127.0.0.1:11434"}, nil, false},
		{"ollama private", config.ContentProviderConfig{Backend: "ollama", Model: "m", Endpoint: "http://192.168.1.20:11434"}, nil, false},
		{"ollama public", config.ContentProviderConfig{Backend: "ollama", Model: "m", Endpoint: "https://gpu.example.com"}, nil, true},
		{"compatible loopback", config.ContentProviderConfig{Backend: "openai-compatible", Model: "m", Endpoint: "http://127.0.0.1:8080/v1"}, nil, false},
		{"compatible public", config.ContentProviderConfig{Backend: "openai-compatible", Model: "m", Endpoint: "https://llm.example.com/v1"}, nil, true},
		{"compatible declared local", config.ContentProviderConfig{Backend: "openai-compatible", Model: "m", Endpoint: "http://gpu.lan:8080/v1"}, []string{"gpu.lan"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HTTP_PROXY", "")
			t.Setenv("HTTPS_PROXY", "")
			t.Setenv("ALL_PROXY", "")
			cp := contentFactory(config.ProvidersConfig{Content: c.cfg, LocalHosts: c.hosts}).Content()
			assert.Equal(t, c.hosted, cp.Hosted)
		})
	}
}

// A content backend that cannot run is a failed provider, never usable.
func TestFactoryContent_UnknownBackendIsNotUsable(t *testing.T) {
	cp := contentFactory(config.ProvidersConfig{Content: config.ContentProviderConfig{Backend: "bogus"}}).Content()
	require.NotNil(t, cp.LLM)
	assert.False(t, cp.Usable())
}

func TestFactoryValidate_ContentRole(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	err := contentFactory(config.ProvidersConfig{Content: config.ContentProviderConfig{Backend: "anthropic"}}).Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "providers.content.backend")

	err = contentFactory(config.ProvidersConfig{Content: config.ContentProviderConfig{Backend: "ollama"}}).Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "providers.content.model")
}

// LLMHosted classifies providers.llm as Content classifies its block:
// unset is the local Ollama endpoint, hosted once that endpoint is not
// local.
func TestFactoryLLMHosted(t *testing.T) {
	cases := []struct {
		name   string
		cfg    config.ProviderBackendConfig
		hosted bool
	}{
		{"unset", config.ProviderBackendConfig{}, false},
		{"auto", config.ProviderBackendConfig{Backend: "auto"}, false},
		{"stub", config.ProviderBackendConfig{Backend: "stub"}, false},
		{"unset public endpoint", config.ProviderBackendConfig{Endpoint: "https://gpu.example.com"}, true},
		{"openai", config.ProviderBackendConfig{Backend: "openai"}, true},
		{"anthropic", config.ProviderBackendConfig{Backend: "anthropic"}, true},
		{"compatible public", config.ProviderBackendConfig{Backend: "openai-compatible", Model: "m", Endpoint: "https://llm.example.com/v1"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HTTP_PROXY", "")
			t.Setenv("HTTPS_PROXY", "")
			t.Setenv("ALL_PROXY", "")
			assert.Equal(t, c.hosted, contentFactory(config.ProvidersConfig{LLM: c.cfg}).LLMHosted())
		})
	}
}

// EmbeddingHosted classifies a built embedder as hostedBackend does a
// role: the stub sends nothing, an Ollama embedder is hosted once its
// endpoint is not local, and an embedder of unknown shape is hosted.
func TestFactoryEmbeddingHosted(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	f := contentFactory(config.ProvidersConfig{LocalHosts: []string{"gpu.lan.example"}})
	cases := []struct {
		name   string
		p      EmbeddingProvider
		hosted bool
	}{
		{"stub", NewStubEmbeddingProvider(), false},
		{"ollama loopback", NewOllamaEmbeddingProvider("http://127.0.0.1:11434", "m"), false},
		{"ollama private network", NewOllamaEmbeddingProvider("http://192.168.1.20:11434", "m"), false},
		{"ollama declared local", NewOllamaEmbeddingProvider("https://gpu.lan.example", "m"), false},
		{"ollama public", NewOllamaEmbeddingProvider("https://embed.example.com", "m"), true},
		{"unknown shape", opaqueEmbedder{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.hosted, f.EmbeddingHosted(c.p))
		})
	}
}

func TestEmbeddingUsable(t *testing.T) {
	assert.False(t, EmbeddingUsable(nil))
	assert.False(t, EmbeddingUsable(NewStubEmbeddingProvider()))
	assert.True(t, EmbeddingUsable(NewOllamaEmbeddingProvider("http://127.0.0.1:11434", "m")))
	assert.True(t, EmbeddingUsable(opaqueEmbedder{}))
}

// opaqueEmbedder names no endpoint.
type opaqueEmbedder struct{}

func (opaqueEmbedder) Name() string    { return "opaque-test" }
func (opaqueEmbedder) Dimensions() int { return 3 }
func (opaqueEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{1, 2, 3}, nil
}
