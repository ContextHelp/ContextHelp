package providers

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/providers/vision"
)

// OllamaLLMProvider generates text using the Ollama chat endpoint.
type OllamaLLMProvider struct {
	kitCaller
}

// ErrModelNotConfigured reports a local backend with no model to run.
// There is no silent default model: it comes from config.
var ErrModelNotConfigured = vision.ErrModelNotConfigured

// NewOllamaLLMProvider creates an Ollama LLM provider with the given
// endpoint and model. An empty model makes Generate fail with
// ErrModelNotConfigured.
func NewOllamaLLMProvider(endpoint, model string) *OllamaLLMProvider {
	if endpoint == "" {
		endpoint = defaultOllamaEndpoint
	}
	return &OllamaLLMProvider{kitCaller{scheme: backendOllama, model: model, baseURL: endpoint}}
}

// WithTimeout returns a copy whose calls are each bounded by d
// (providers.<role>.timeout); d <= 0 keeps the default. A run's
// WithCallTimeout wins over it.
func (p *OllamaLLMProvider) WithTimeout(d time.Duration) *OllamaLLMProvider {
	cp := *p
	cp.timeout = d
	return &cp
}

// WithHTTPClient returns a copy that sends requests through c.
func (p *OllamaLLMProvider) WithHTTPClient(c *http.Client) *OllamaLLMProvider {
	cp := *p
	cp.client = c
	return &cp
}

// WithLocalHosts returns a copy that counts an endpoint on one of hosts
// (providers.local_hosts) as local when it prices a call.
func (p *OllamaLLMProvider) WithLocalHosts(hosts []string) *OllamaLLMProvider {
	cp := *p
	cp.localHosts = hosts
	return &cp
}

func (p *OllamaLLMProvider) Name() string { return backendOllama }

// Endpoint is the URL the provider calls.
func (p *OllamaLLMProvider) Endpoint() string { return p.baseURL }

// Model is the model the provider calls; provenance on derived text records it.
func (p *OllamaLLMProvider) Model() string { return p.model }

// Generate answers prompt. Any non-2xx answer is an error, never an empty
// reply: a 503, a 401 or a proxy's page carries no reply.
func (p *OllamaLLMProvider) Generate(ctx context.Context, prompt string) (string, error) {
	r, err := p.Reply(ctx, prompt)
	return r.Text, err
}

// Reply answers prompt with the whole reply (see Replier): its
// FinishReason is the server's done_reason, "length" for a reply cut at
// the token limit.
func (p *OllamaLLMProvider) Reply(ctx context.Context, prompt string) (Reply, error) {
	if p.model == "" {
		return Reply{}, fmt.Errorf("ollama llm: %w (set providers.llm.model)", ErrModelNotConfigured)
	}
	return p.complete(ctx, prompt)
}
