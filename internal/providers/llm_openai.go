package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// OpenAILLMProvider generates text using the OpenAI chat completions API,
// or a server of the operator's that speaks it (see
// NewOpenAICompatibleLLMProvider).
type OpenAILLMProvider struct {
	kitCaller
	// role is the providers.<role> section the provider is configured in,
	// named by its errors; "" is llm.
	role string
}

// NewOpenAILLMProvider creates an OpenAI LLM provider that authenticates with apiKey.
// An empty apiKey makes every request fail; the caller resolves the key.
func NewOpenAILLMProvider(apiKey, model string) *OpenAILLMProvider {
	if model == "" {
		model = defaultOpenAILLMModel
	}
	return &OpenAILLMProvider{kitCaller: kitCaller{scheme: "openai", model: model, apiKey: apiKey}}
}

// NewOpenAICompatibleLLMProvider creates a provider that calls the
// OpenAI-compatible server at baseURL, the API root as the server serves
// it (mlx_lm.server: http://127.0.0.1:8080/v1), for model. It sends no
// key unless WithAPIKey gives one: OPENAI_API_KEY is OpenAI's and never
// leaves for another server (kit binds it to OpenAI's endpoint).
// An empty model makes Generate fail with ErrModelNotConfigured.
func NewOpenAICompatibleLLMProvider(baseURL, model string) *OpenAILLMProvider {
	return &OpenAILLMProvider{kitCaller: kitCaller{scheme: "openai", model: model, baseURL: baseURL}}
}

// WithRole returns a copy of the provider whose errors name role's config
// section (summarization), not llm's.
func (p *OpenAILLMProvider) WithRole(role string) *OpenAILLMProvider {
	cp := *p
	cp.role = role
	cp.kitCaller.role = role
	return &cp
}

// WithAPIKey returns a copy of the provider that sends key to its server
// as a bearer token, for a server that wants one. An empty key sends none.
// kit refuses a key over plain http to a host other than loopback.
func (p *OpenAILLMProvider) WithAPIKey(key string) *OpenAILLMProvider {
	cp := *p
	cp.apiKey = key
	return &cp
}

// WithTimeout returns a copy whose calls are each bounded by d
// (providers.<role>.timeout); d <= 0 keeps the default. A run's
// WithCallTimeout wins over it.
func (p *OpenAILLMProvider) WithTimeout(d time.Duration) *OpenAILLMProvider {
	cp := *p
	cp.timeout = d
	return &cp
}

// WithHTTPClient returns a copy of the provider using the given HTTP client.
// Used in tests to inject a VCR-backed client.
func (p *OpenAILLMProvider) WithHTTPClient(c *http.Client) *OpenAILLMProvider {
	cp := *p
	cp.client = c
	return &cp
}

// WithLocalHosts returns a copy that counts a server on one of hosts
// (providers.local_hosts) as local when it prices a call.
func (p *OpenAILLMProvider) WithLocalHosts(hosts []string) *OpenAILLMProvider {
	cp := *p
	cp.localHosts = hosts
	return &cp
}

// Name is the backend: openai, or openai-compatible for a server of the
// operator's.
func (p *OpenAILLMProvider) Name() string {
	if p.baseURL != "" {
		return backendOpenAICompatible
	}
	return backendOpenAI
}

// Endpoint is the URL of a compatible server; "" for api.openai.com,
// which has a fixed host (see EndpointOf).
func (p *OpenAILLMProvider) Endpoint() string { return p.baseURL }

// Model is the model the provider calls; provenance on derived text records it.
func (p *OpenAILLMProvider) Model() string { return p.model }

func (p *OpenAILLMProvider) Generate(ctx context.Context, prompt string) (string, error) {
	r, err := p.Reply(ctx, prompt)
	return r.Text, err
}

// Reply answers prompt with the whole reply (see Replier).
func (p *OpenAILLMProvider) Reply(ctx context.Context, prompt string) (Reply, error) {
	switch {
	case p.baseURL != "" && p.model == "":
		role := p.role
		if role == "" {
			role = roleLLM
		}
		return Reply{}, fmt.Errorf("openai-compatible %s: %w (set providers.%s.model)", role, ErrModelNotConfigured, role)
	case p.baseURL == "" && p.apiKey == "":
		return Reply{}, errors.New("OPENAI_API_KEY not set in the secrets store or environment")
	}
	return p.complete(ctx, prompt)
}
