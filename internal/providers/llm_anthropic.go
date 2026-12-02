package providers

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// anthropicMaxTokens caps an Anthropic reply: the Messages API requires a limit.
const anthropicMaxTokens = 1024

// AnthropicLLMProvider generates text using the Anthropic Messages API.
type AnthropicLLMProvider struct {
	kitCaller
}

// NewAnthropicLLMProvider creates an Anthropic LLM provider that authenticates with apiKey.
// An empty apiKey makes every request fail; the caller resolves the key.
func NewAnthropicLLMProvider(apiKey, model string) *AnthropicLLMProvider {
	if model == "" {
		model = defaultAnthropicLLMModel
	}
	return &AnthropicLLMProvider{kitCaller{scheme: "anthropic", model: model, apiKey: apiKey, maxTokens: anthropicMaxTokens}}
}

// WithTimeout returns a copy whose calls are each bounded by d
// (providers.<role>.timeout); d <= 0 keeps the default. A run's
// WithCallTimeout wins over it.
func (p *AnthropicLLMProvider) WithTimeout(d time.Duration) *AnthropicLLMProvider {
	cp := *p
	cp.timeout = d
	return &cp
}

// WithRole returns a copy of the provider whose timeout errors name role's
// config section (summarization), not llm's.
func (p *AnthropicLLMProvider) WithRole(role string) *AnthropicLLMProvider {
	cp := *p
	cp.role = role
	return &cp
}

// WithHTTPClient returns a copy of the provider that sends requests through c.
func (p *AnthropicLLMProvider) WithHTTPClient(c *http.Client) *AnthropicLLMProvider {
	cp := *p
	cp.client = c
	return &cp
}

func (p *AnthropicLLMProvider) Name() string { return backendAnthropic }

// Model is the model the provider calls; provenance on derived text records it.
func (p *AnthropicLLMProvider) Model() string { return p.model }

func (p *AnthropicLLMProvider) Generate(ctx context.Context, prompt string) (string, error) {
	r, err := p.Reply(ctx, prompt)
	return r.Text, err
}

// Reply answers prompt with the whole reply (see Replier).
func (p *AnthropicLLMProvider) Reply(ctx context.Context, prompt string) (Reply, error) {
	if p.apiKey == "" {
		return Reply{}, errors.New("ANTHROPIC_API_KEY not set in the secrets store or environment")
	}
	return p.complete(ctx, prompt)
}
