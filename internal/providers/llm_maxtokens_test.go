package providers

import "testing"

func TestWithMaxTokensLimitsOnlyTheProviderItIsGivenACopyOf(t *testing.T) {
	o := NewOllamaLLMProvider("http://localhost:11434", "m")
	capped, ok := WithMaxTokens(o, 256).(*OllamaLLMProvider)
	if !ok || capped.maxTokens != 256 {
		t.Fatalf("capped = %#v", capped)
	}
	if o.maxTokens != 0 {
		t.Errorf("the original provider was changed: maxTokens %d", o.maxTokens)
	}
	if capped.Model() != "m" || capped.Endpoint() != "http://localhost:11434" {
		t.Errorf("the copy lost its model or endpoint: %+v", capped)
	}
	if got := WithMaxTokens(o, 0); got != LLMProvider(o) {
		t.Error("a limit of 0 must leave the provider as it is")
	}
	stub := NewStubLLMProvider()
	if got := WithMaxTokens(stub, 10); got != stub {
		t.Error("a provider with no limit to set is returned as it is")
	}
	if got := WithMaxTokens(nil, 10); got != nil {
		t.Errorf("nil provider = %v", got)
	}
}
