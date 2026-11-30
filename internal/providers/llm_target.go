package providers

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
)

// The models a hosted LLM backend is asked for when config names none.
const (
	defaultOpenAILLMModel    = "gpt-4o-mini"
	defaultAnthropicLLMModel = "claude-haiku-4-5-20251001"
)

// LLMTarget is where the calls of an LLM role go: the backend (the Name
// of the provider the factory builds), the model and the endpoint ("" for
// a hosted API's own host).
type LLMTarget struct {
	Backend, Model, Endpoint string
}

// ResolveLLM is the target of an LLM role configured as c, from the
// config alone: nothing is built, probed or looked up. Factory.LLM builds
// a provider for c that reports the same name, model and endpoint.
func ResolveLLM(c config.ProviderBackendConfig) LLMTarget {
	switch c.Backend {
	case backendOpenAI:
		return LLMTarget{Backend: backendOpenAI, Model: orDefault(hostedLLMModel(c), defaultOpenAILLMModel)}
	case backendAnthropic:
		return LLMTarget{Backend: backendAnthropic, Model: orDefault(hostedLLMModel(c), defaultAnthropicLLMModel)}
	case backendOpenAICompatible:
		return LLMTarget{Backend: backendOpenAICompatible, Model: c.Model, Endpoint: c.Endpoint}
	case backendStub:
		return LLMTarget{Backend: backendStub}
	default: // ollama, "auto" or empty: local Ollama, as Factory.LLM
		endpoint := c.Endpoint
		if endpoint == "" {
			endpoint = defaultOllamaEndpoint
		}
		return LLMTarget{Backend: backendOllama, Model: c.Model, Endpoint: endpoint}
	}
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// IsStub reports whether the target is the stub, which makes no call.
func (t LLMTarget) IsStub() bool { return t.Backend == backendStub }

// NeedsCatalogPrice reports whether a call to t costs what the model
// catalog says: a hosted backend (openai, anthropic) off this machine and
// network. A local server is free, and an operator's own server
// (openai-compatible, Ollama) off the network is never priced, whatever
// the catalog holds.
func (t LLMTarget) NeedsCatalogPrice() bool {
	switch t.Backend {
	case backendOpenAI, backendAnthropic:
		return !netloc.Local(t.Endpoint)
	}
	return false
}

// Priced reports whether a call to t would cost a known price, by the rule
// CallUsage.Cost applies to a completed call: a server on this machine or
// its private network is free, a hosted model needs a catalog price, and
// an operator's own server (openai-compatible, Ollama) off the network has
// none.
func (t LLMTarget) Priced(ctx context.Context) bool {
	_, ok := CallUsage{Scheme: t.Backend, Model: t.Model, Local: netloc.Local(t.Endpoint)}.Cost(ctx)
	return ok
}
