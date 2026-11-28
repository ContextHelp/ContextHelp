package providers

import (
	"context"
	"fmt"
	"net/http"
)

// OpenAILLMProvider generates text using the OpenAI chat completions API,
// or any server that speaks it (see WithBaseURL).
type OpenAILLMProvider struct {
	kitCaller
}

// NewOpenAILLMProvider creates an OpenAI LLM provider that authenticates with apiKey.
// An empty apiKey makes every request fail; the caller resolves the key.
func NewOpenAILLMProvider(apiKey, model string) *OpenAILLMProvider {
	if model == "" {
		model = "gpt-4o-mini"
	}
	return &OpenAILLMProvider{kitCaller{scheme: "openai", model: model, apiKey: apiKey}}
}

// WithHTTPClient returns a copy of the provider using the given HTTP client.
// Used in tests to inject a VCR-backed client.
func (p *OpenAILLMProvider) WithHTTPClient(c *http.Client) *OpenAILLMProvider {
	cp := *p
	cp.client = c
	return &cp
}

// WithBaseURL returns a copy that calls an OpenAI-compatible server at
// baseURL, the API root as the server serves it (for example
// http://host:8080/v1), in place of api.openai.com. Such a server may take
// no key.
func (p *OpenAILLMProvider) WithBaseURL(baseURL string) *OpenAILLMProvider {
	cp := *p
	cp.baseURL = baseURL
	return &cp
}

func (p *OpenAILLMProvider) Name() string { return backendOpenAI }

// Endpoint is the URL of an overridden server; "" for api.openai.com,
// which has a fixed host (see EndpointOf).
func (p *OpenAILLMProvider) Endpoint() string { return p.baseURL }

// Model is the model the provider calls; provenance on derived text records it.
func (p *OpenAILLMProvider) Model() string { return p.model }

func (p *OpenAILLMProvider) Generate(ctx context.Context, prompt string) (string, error) {
	if p.apiKey == "" && p.baseURL == "" {
		return "", fmt.Errorf("OPENAI_API_KEY not set in the secrets store or environment")
	}
	return p.complete(ctx, prompt)
}
