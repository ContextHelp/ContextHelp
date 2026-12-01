package providers

import (
	"context"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
	"github.com/ideacrafterslabs/ctxt/internal/providers/vision"
)

// The models a hosted LLM backend is asked for when config names none.
const (
	defaultOpenAILLMModel    = "gpt-4o-mini"
	defaultAnthropicLLMModel = "claude-haiku-4-5-20251001"
)

// Target is where the calls of a provider role (llm, vision,
// summarization, embedding) go: the backend (the Name of the provider the
// factory builds, or the embedding backend), the model and the endpoint
// ("" for a hosted API's own host).
type Target struct {
	Backend, Model, Endpoint string
}

// ResolveLLM is the target of an LLM role configured as c, from the
// config alone: nothing is built, probed or looked up. Factory.LLM builds
// a provider for c that reports the same name, model and endpoint.
func ResolveLLM(c config.ProviderBackendConfig) Target {
	switch c.Backend {
	case backendOpenAI:
		return Target{Backend: backendOpenAI, Model: orDefault(hostedLLMModel(c), defaultOpenAILLMModel)}
	case backendAnthropic:
		return Target{Backend: backendAnthropic, Model: orDefault(hostedLLMModel(c), defaultAnthropicLLMModel)}
	case backendOpenAICompatible:
		return Target{Backend: backendOpenAICompatible, Model: c.Model, Endpoint: c.Endpoint}
	case backendStub:
		return Target{Backend: backendStub}
	default: // ollama, "auto" or empty: local Ollama, as Factory.LLM
		endpoint := c.Endpoint
		if endpoint == "" {
			endpoint = defaultOllamaEndpoint
		}
		return Target{Backend: backendOllama, Model: c.Model, Endpoint: endpoint}
	}
}

// ResolveVision is the target of a vision role configured as c, from the
// config alone, as ResolveLLM: Factory.Vision builds a provider for c that
// reports the same name, model and endpoint. auto runs a local Ollama
// model when the probe finds it, else the stub: read from config, it is
// that Ollama model (the stub when no model is set), so a check built on
// this is over-conservative, never under. An unknown backend is auto, as
// in the factory.
func ResolveVision(c config.ProviderBackendConfig) Target {
	hosted := func(backend, def string) Target {
		return Target{Backend: backend, Model: orDefault(hostedVisionModel(c.Model), def)}
	}
	switch c.Backend {
	case backendOllama:
		return Target{Backend: backendOllama, Model: c.Model, Endpoint: strings.TrimRight(localEndpointOf(c), "/")}
	case backendOpenAI:
		return hosted(backendOpenAI, vision.DefaultOpenAIModel)
	case backendAnthropic:
		return hosted(backendAnthropic, vision.DefaultAnthropicModel)
	case backendGemini:
		return hosted(backendGemini, vision.DefaultGeminiModel)
	case backendOpenRouter:
		return hosted(backendOpenRouter, vision.DefaultOpenRouterModel)
	case backendStub:
		return Target{Backend: backendStub}
	default: // auto: a local Ollama model, never a hosted backend
		if c.Model == "" {
			return Target{Backend: backendStub}
		}
		return Target{Backend: backendOllama, Model: c.Model, Endpoint: localEndpointOf(c)}
	}
}

// ResolveSummarization is the target of a summarization role configured
// as c, from the config alone, as ResolveLLM: Factory.Summarization
// builds a provider for c that reports the same name, model and endpoint.
// A hosted backend is asked for the configured model as is. A backend the
// factory does not know builds a provider that makes no call: the stub.
func ResolveSummarization(c config.ProviderBackendConfig) Target {
	switch c.Backend {
	case backendOpenAI:
		return Target{Backend: backendOpenAI, Model: orDefault(c.Model, defaultOpenAILLMModel)}
	case backendAnthropic:
		return Target{Backend: backendAnthropic, Model: orDefault(c.Model, defaultAnthropicLLMModel)}
	case backendOpenAICompatible:
		return Target{Backend: backendOpenAICompatible, Model: c.Model, Endpoint: c.Endpoint}
	case "", backendAuto, backendOllama:
		return Target{Backend: backendOllama, Model: c.Model, Endpoint: strings.TrimRight(localEndpointOf(c), "/")}
	default: // stub, or unknown: no call
		return Target{Backend: backendStub}
	}
}

// EmbeddingTarget is the target of an embedding model resolved to
// backend, model and endpoint (embeddings.Resolved). Only an Ollama
// backend calls anything; any other (the stub, or one no provider is
// built for) is the stub.
func EmbeddingTarget(backend, model, endpoint string) Target {
	if backend != backendOllama {
		return Target{Backend: backendStub}
	}
	return Target{Backend: backendOllama, Model: model, Endpoint: endpoint}
}

// localEndpointOf is the Ollama endpoint c names, or the local default.
func localEndpointOf(c config.ProviderBackendConfig) string {
	if c.Endpoint != "" {
		return c.Endpoint
	}
	return defaultOllamaEndpoint
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// IsStub reports whether the target is the stub, which makes no call.
func (t Target) IsStub() bool { return t.Backend == backendStub }

// NeedsCatalogPrice reports whether a call to t costs what the model
// catalog says: a hosted backend (openai, anthropic, gemini, openrouter)
// off this machine and network. A local server is free, and an operator's own server
// (openai-compatible, Ollama) off the network is never priced, whatever
// the catalog holds. hosts are the host names the operator declares local
// (providers.local_hosts).
func (t Target) NeedsCatalogPrice(hosts netloc.Hosts) bool {
	if !t.hostedBackend() {
		return false
	}
	// hosts never make a hosted backend local: only an operator's own
	// server (ollama, openai-compatible) can be on a declared host.
	return !netloc.Local(t.Endpoint, nil)
}

// hostedBackend reports whether t's backend is a hosted API.
func (t Target) hostedBackend() bool {
	switch t.Backend {
	case backendOpenAI, backendAnthropic, backendGemini, backendOpenRouter:
		return true
	}
	return false
}

// Priced reports whether a call to t would cost a known price, by the rule
// CallUsage.Cost applies to a completed call: a server on this machine or
// its private network (or on one of hosts, the providers.local_hosts the
// operator declares local) is free, a hosted model needs a catalog price,
// and an operator's own server (openai-compatible, Ollama) off the network
// has none. hosts apply to an operator's own server only, never to a
// hosted backend.
func (t Target) Priced(ctx context.Context, hosts netloc.Hosts) bool {
	if t.hostedBackend() {
		hosts = nil
	}
	_, ok := CallUsage{Scheme: t.Backend, Model: t.Model, Local: netloc.Local(t.Endpoint, hosts)}.Cost(ctx)
	return ok
}
