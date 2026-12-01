package providers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"hop.top/kit/go/storage/secret/memory"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// llmConfigs are LLM role configs covering each backend and default.
var llmConfigs = map[string]config.ProviderBackendConfig{
	"auto":              {Backend: "auto", Model: "m"},
	"empty backend":     {Model: "m"},
	"ollama":            {Backend: backendOllama, Model: "m", Endpoint: "http://127.0.0.1:11434"},
	"ollama default ep": {Backend: backendOllama, Model: "m"},
	"openai":            {Backend: backendOpenAI, Model: "gpt-x"},
	"openai defaulted":  config.ProviderBackendConfig{Backend: backendOpenAI}.WithLLMDefaults(),
	"anthropic":         {Backend: backendAnthropic, Model: "claude-x"},
	"anthropic default": config.ProviderBackendConfig{Backend: backendAnthropic}.WithLLMDefaults(),
	"compatible":        {Backend: backendOpenAICompatible, Model: "m", Endpoint: "https://llm.example.com/v1"},
}

// ResolveLLM, from config alone, names the backend, model and endpoint of
// the provider the factory builds for the same config.
func TestResolveLLMAgreesWithFactory(t *testing.T) {
	for name, c := range llmConfigs {
		t.Run(name, func(t *testing.T) {
			p := NewFactory(config.ProvidersConfig{LLM: c}, memory.New()).LLM()
			got := ResolveLLM(c)
			want := Target{Backend: p.Name(), Model: modelOf(p), Endpoint: EndpointOf(p)}
			if got != want {
				t.Errorf("ResolveLLM = %+v, factory builds %+v", got, want)
			}
		})
	}
}

// A target needs a catalog price only when it is hosted: a local server
// is free and an operator's openai-compatible server is never priced.
func TestLLMTargetNeedsCatalogPrice(t *testing.T) {
	cases := map[string]bool{
		"openai": true, "anthropic": true,
		"auto": false, "ollama": false, "ollama default ep": false, "compatible": false,
	}
	for name, want := range cases {
		if got := ResolveLLM(llmConfigs[name]).NeedsCatalogPrice(nil); got != want {
			t.Errorf("%s: NeedsCatalogPrice = %v, want %v", name, got, want)
		}
	}
}

// visionConfigs are vision role configs covering each backend and default;
// "auto" names a model a probe server lists, so the factory builds it.
func visionConfigs(probe string) map[string]config.ProviderBackendConfig {
	return map[string]config.ProviderBackendConfig{
		"auto found":         {Backend: "auto", Model: "llava", Endpoint: probe},
		"auto no model":      {Backend: "auto"},
		"ollama":             {Backend: backendOllama, Model: "llava", Endpoint: "http://127.0.0.1:11434/"},
		"ollama default ep":  {Backend: backendOllama, Model: "llava"},
		"openai":             {Backend: backendOpenAI, Model: "gpt-v"},
		"openai default":     {Backend: backendOpenAI},
		"openai local model": {Backend: backendOpenAI, Model: config.DefaultVisionModel},
		"anthropic":          {Backend: backendAnthropic, Model: "claude-v"},
		"anthropic default":  {Backend: backendAnthropic},
		"gemini":             {Backend: backendGemini, Model: "gemini-v"},
		"gemini default":     {Backend: backendGemini},
		"openrouter":         {Backend: backendOpenRouter, Model: "vendor/v"},
		"openrouter default": {Backend: backendOpenRouter},
		"stub":               {Backend: backendStub},
	}
}

// ResolveVision, from config alone, names the backend, model and endpoint
// of the provider the factory builds for the same config.
func TestResolveVisionAgreesWithFactory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[{"name":"llava:latest","model":"llava:latest"}]}`))
	}))
	t.Cleanup(srv.Close)
	for name, c := range visionConfigs(srv.URL) {
		t.Run(name, func(t *testing.T) {
			p := NewFactory(config.ProvidersConfig{Vision: c}, memory.New()).Vision()
			if r, ok := p.(recordingVision); ok {
				p = r.Provider
			}
			want := Target{Backend: p.Name(), Model: modelOf(p), Endpoint: EndpointOf(p)}
			if got := ResolveVision(c); got != want {
				t.Errorf("ResolveVision = %+v, factory builds %+v", got, want)
			}
		})
	}
}

// summarizationConfigs cover each summarization backend and default.
var summarizationConfigs = map[string]config.ProviderBackendConfig{
	"auto":              {Backend: "auto", Model: "m"},
	"empty backend":     {Model: "m"},
	"ollama":            {Backend: backendOllama, Model: "m", Endpoint: "http://127.0.0.1:11434/"},
	"ollama default ep": {Backend: backendOllama, Model: "m"},
	"openai":            {Backend: backendOpenAI, Model: "gpt-s"},
	"openai default":    {Backend: backendOpenAI},
	// A defaulted local model is sent to the hosted API as is.
	"openai defaulted":  config.ProviderBackendConfig{Backend: backendOpenAI}.WithLLMDefaults(),
	"anthropic":         {Backend: backendAnthropic, Model: "claude-s"},
	"anthropic default": {Backend: backendAnthropic},
	"compatible":        {Backend: backendOpenAICompatible, Model: "s", Endpoint: "http://127.0.0.1:8080/v1"},
	"compatible remote": {Backend: backendOpenAICompatible, Model: "s", Endpoint: "https://llm.example.com/v1"},
	"stub":              {Backend: backendStub},
}

// ResolveSummarization, from config alone, names the backend, model and
// endpoint of the provider the factory builds for the same config.
func TestResolveSummarizationAgreesWithFactory(t *testing.T) {
	for name, c := range summarizationConfigs {
		t.Run(name, func(t *testing.T) {
			p := NewFactory(config.ProvidersConfig{Summarization: c}, memory.New()).Summarization()
			want := Target{Backend: p.Name(), Model: modelOf(p), Endpoint: EndpointOf(p)}
			if got := ResolveSummarization(c); got != want {
				t.Errorf("ResolveSummarization = %+v, factory builds %+v", got, want)
			}
		})
	}
}

// A hosted vision backend needs a catalog price, as a hosted LLM does.
func TestVisionTargetNeedsCatalogPrice(t *testing.T) {
	for name, want := range map[string]bool{
		"openai": true, "anthropic": true, "gemini": true, "openrouter": true,
		"ollama": false, "auto found": false, "stub": false,
	} {
		if got := ResolveVision(visionConfigs("http://127.0.0.1:11434")[name]).NeedsCatalogPrice(nil); got != want {
			t.Errorf("%s: NeedsCatalogPrice = %v, want %v", name, got, want)
		}
	}
}

// Only an Ollama embedding backend calls anything.
func TestEmbeddingTarget(t *testing.T) {
	if got := EmbeddingTarget(backendOllama, "nomic", "http://127.0.0.1:11434"); got != (Target{Backend: backendOllama, Model: "nomic", Endpoint: "http://127.0.0.1:11434"}) {
		t.Errorf("ollama: %+v", got)
	}
	for _, b := range []string{backendStub, "no-such"} {
		if !EmbeddingTarget(b, "m", "").IsStub() {
			t.Errorf("%s: not the stub", b)
		}
	}
}
