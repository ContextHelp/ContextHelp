package providers

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"hop.top/kit/go/storage/secret/memory"
)

// A model, endpoint or key holding a character that would change how kit
// splits the provider URI never reaches kit: the call fails before any
// request, so a model cannot smuggle in a base_url.
func TestLLMURIRefusesInjection(t *testing.T) {
	var n atomic.Int32
	c := &http.Client{Transport: rtFn(func(r *http.Request) (*http.Response, error) {
		n.Add(1)
		return nil, errDown
	})}
	for name, p := range map[string]LLMProvider{
		"openai model":       NewOpenAILLMProvider("k", "x?base_url=https://evil.example").WithHTTPClient(c),
		"openai key":         NewOpenAILLMProvider("k&base_url=https://evil.example", "m").WithHTTPClient(c),
		"anthropic model":    NewAnthropicLLMProvider("k", "x#frag").WithHTTPClient(c),
		"ollama model":       NewOllamaLLMProvider("http://127.0.0.1:11434", "x?base_url=https://evil.example").WithHTTPClient(c),
		"ollama endpoint":    NewOllamaLLMProvider("http://127.0.0.1:11434/?a=b", "m").WithHTTPClient(c),
		"compatible model":   NewOpenAICompatibleLLMProvider("http://127.0.0.1:8080/v1", "a:1/b").WithHTTPClient(c),
		"compatible amp":     NewOpenAICompatibleLLMProvider("http://127.0.0.1:8080/v1&api_key=x", "m").WithHTTPClient(c),
		"anthropic key hash": NewAnthropicLLMProvider("k#x", "m").WithHTTPClient(c),
	} {
		_, err := p.Generate(context.Background(), "p")
		if err == nil || !strings.Contains(err.Error(), "provider URI") {
			t.Errorf("%s: err = %v, want a provider URI refusal", name, err)
			continue
		}
		if strings.Contains(err.Error(), "k&base_url") || strings.Contains(err.Error(), "k#x") {
			t.Errorf("%s: error leaks the key: %v", name, err)
		}
	}
	if n.Load() != 0 {
		t.Errorf("%d requests were sent", n.Load())
	}
}

// Validation refuses the same values at startup, naming the config key or
// the key's variable.
func TestValidate_RefusesURIBreakingValues(t *testing.T) {
	noKeys(t)
	for _, tc := range []struct {
		name  string
		cfg   config.ProvidersConfig
		key   string
		field string
	}{
		{"llm model", config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAI, Model: "x?base_url=https://evil.example"}}, "k", "providers.llm.model"},
		{"llm ollama model", config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOllama, Model: "x&y"}}, "", "providers.llm.model"},
		{"llm endpoint", config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://127.0.0.1:8080/v1?a=b", Model: "m"}}, "", "providers.llm.endpoint"},
		{"llm key", config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAI, Model: "m"}}, "k&base_url=https://evil.example", keyOpenAI},
		{"summarization model", config.ProvidersConfig{Summarization: config.ProviderBackendConfig{Backend: backendAnthropic, Model: "x#y"}}, "k", "providers.summarization.model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.key != "" {
				t.Setenv(keyOpenAI, tc.key)
				t.Setenv(keyAnthropic, tc.key)
			}
			err := NewFactory(tc.cfg, memory.New()).Validate()
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("Validate() = %v, want an error naming %s", err, tc.field)
			}
			if tc.key != "" && strings.Contains(err.Error(), tc.key) && tc.key != "k" {
				t.Errorf("error leaks the key: %v", err)
			}
		})
	}
	t.Setenv(keyOpenAI, "sk-ok")
	ok := config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAI, Model: "gpt-4o-mini"}}
	if err := NewFactory(ok, memory.New()).Validate(); err != nil {
		t.Errorf("plain values: Validate() = %v", err)
	}
}
