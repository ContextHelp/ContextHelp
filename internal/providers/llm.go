package providers

import "context"

// LLMProvider generates text from a prompt.
type LLMProvider interface {
	Generate(ctx context.Context, prompt string) (string, error)
	Name() string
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
