package providers

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
)

// ContentProvider is the model `ctxt content` generates with and the
// egress rule that bounds what it is sent (ADR-090 §10, §14).
type ContentProvider struct {
	// LLM is the model: the providers.content one, or providers.llm when
	// the block is unset.
	LLM LLMProvider
	// Hosted reports that a third party sees the text sent: a vendor API,
	// or an endpoint that is not loopback, private or a declared local
	// host.
	Hosted bool
	// AllowClasses and AllowEncrypted lift the default drop of a hosted
	// backend (personal-class and encrypted objects). They never matter to
	// a local one.
	AllowClasses   []string
	AllowEncrypted bool
	// ContextChars is the source text budget of one call.
	ContextChars int
}

// Usable reports whether the model can generate (LLMUsable).
func (c ContentProvider) Usable() bool { return LLMUsable(c.LLM) }

// LLMUsable reports whether p can generate: one is configured, and it
// is neither the stub (the role is unavailable) nor a backend that
// cannot run, looking through wrappers.
func LLMUsable(p LLMProvider) bool {
	return p != nil && !IsStub(p) && !IsFailed(p) && !IsFailed(unwrapLLM(p))
}

// unwrapLLM looks through wrappers that expose the provider they wrap.
func unwrapLLM(p LLMProvider) LLMProvider {
	for {
		w, ok := p.(interface{ Unwrap() LLMProvider })
		if !ok {
			return p
		}
		p = w.Unwrap()
	}
}

// Content resolves the content role: providers.content when it names a
// model of its own, else the providers.llm provider, with the content
// egress rule either way.
func (f *Factory) Content() ContentProvider {
	c := f.cfg.Content
	cp := ContentProvider{
		AllowClasses:   append([]string(nil), c.Egress.AllowClasses...),
		AllowEncrypted: c.Egress.AllowEncrypted,
		ContextChars:   c.ContextChars,
	}
	if cp.ContextChars <= 0 {
		cp.ContextChars = config.DefaultContentContextChars
	}
	bc, role := f.cfg.LLM, roleLLM
	if c.Set() {
		bc, role = c.BackendConfig(), roleContent
	}
	cp.LLM = recordLLM(f.llmFor(role, bc))
	cp.Hosted = f.hostedBackend(bc)
	return cp
}

// LLMHosted reports whether the providers.llm backend sends text to a
// third party (hostedBackend): unset and auto are the Ollama endpoint,
// hosted once it is not local.
func (f *Factory) LLMHosted() bool { return f.hostedBackend(f.cfg.LLM) }

// EmbeddingHosted reports whether the built embedder p sends text to a
// third party, judged as hostedBackend judges a role: the stub sends
// nothing, an Ollama embedder is hosted once its endpoint is not local,
// and an embedder naming no endpoint is hosted.
func (f *Factory) EmbeddingHosted(p EmbeddingProvider) bool {
	if !EmbeddingUsable(p) {
		return false
	}
	e, ok := p.(interface{ Endpoint() string })
	if !ok {
		return true
	}
	return f.hostedBackend(config.ProviderBackendConfig{Backend: backendOllama, Endpoint: e.Endpoint()})
}

// hostedBackend reports whether the backend c names sends text to a third
// party. A vendor API always does; an Ollama or openai-compatible server
// does unless its endpoint is loopback, on the private network, or a host
// the operator declared local (providers.local_hosts). The stub sends
// nothing.
func (f *Factory) hostedBackend(c config.ProviderBackendConfig) bool {
	switch c.Backend {
	case backendOpenAI, backendAnthropic:
		return true
	case backendStub:
		return false
	case backendOpenAICompatible:
		return !netloc.Local(c.Endpoint, f.cfg.LocalHosts)
	default: // ollama, auto, "": the Ollama endpoint
		return !netloc.Local(f.localEndpoint(c), f.cfg.LocalHosts)
	}
}

// failedContentLLM stands in for a content backend name no provider
// exists for: every call returns why.
type failedContentLLM struct{ failed }

func (p failedContentLLM) Generate(context.Context, string) (string, error) { return "", p.err }
