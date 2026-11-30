package providers

import (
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
			want := LLMTarget{Backend: p.Name(), Model: modelOf(p), Endpoint: EndpointOf(p)}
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
		if got := ResolveLLM(llmConfigs[name]).NeedsCatalogPrice(); got != want {
			t.Errorf("%s: NeedsCatalogPrice = %v, want %v", name, got, want)
		}
	}
}
