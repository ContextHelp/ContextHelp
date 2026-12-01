package providers

import "context"

// LLMProvider generates text from a prompt.
type LLMProvider interface {
	Generate(ctx context.Context, prompt string) (string, error)
	Name() string
}

// Replier is an LLMProvider that also reports the whole reply: why the
// model stopped (a reply cut at the token limit is Truncated) and the
// tokens it used.
type Replier interface {
	Reply(ctx context.Context, prompt string) (Reply, error)
}

// GenerateReply answers prompt through p with the whole reply when p
// reports one, else with the text alone and no finish reason.
func GenerateReply(ctx context.Context, p LLMProvider, prompt string) (Reply, error) {
	if r, ok := p.(Replier); ok {
		return r.Reply(ctx, prompt)
	}
	text, err := p.Generate(ctx, prompt)
	if err != nil {
		return Reply{}, err
	}
	return Reply{Text: text}, nil
}

// NewStubLLMProvider returns a stub that returns a canned response.
func NewStubLLMProvider() LLMProvider { return &stubLLMProvider{} }

// StubLLMProvider is an exported alias so capability checks can type-assert against it.
type StubLLMProvider = stubLLMProvider

// IsStub reports whether p is the stub LLM provider, looking through
// wrappers that expose the provider they wrap with Unwrap.
func IsStub(p LLMProvider) bool {
	for p != nil {
		if _, ok := p.(*StubLLMProvider); ok {
			return true
		}
		w, ok := p.(interface{ Unwrap() LLMProvider })
		if !ok {
			return false
		}
		p = w.Unwrap()
	}
	return false
}

type stubLLMProvider struct{}

func (s *stubLLMProvider) Name() string { return backendStub }
func (s *stubLLMProvider) Generate(_ context.Context, prompt string) (string, error) {
	end := len(prompt)
	if end > 50 {
		end = 50
	}
	return "[stub response for: " + prompt[:end] + "...]", nil
}

// WithMaxTokens returns p limited to n output tokens per call when p's
// backend takes a limit (OpenAI-compatible, Anthropic); any other provider
// is returned as it is, and a backend that ignores the limit keeps
// ignoring it. n not above zero leaves p unchanged.
func WithMaxTokens(p LLMProvider, n int) LLMProvider {
	if n <= 0 {
		return p
	}
	switch v := p.(type) {
	case *OllamaLLMProvider:
		c := *v
		c.maxTokens = n
		return &c
	case *OpenAILLMProvider:
		c := *v
		c.maxTokens = n
		return &c
	case *AnthropicLLMProvider:
		c := *v
		c.maxTokens = n
		return &c
	}
	return p
}
