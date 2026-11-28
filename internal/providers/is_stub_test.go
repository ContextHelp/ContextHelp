package providers

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

func TestIsStub(t *testing.T) {
	f := NewFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "stub"}}, nil)
	if !IsStub(f.LLM()) {
		t.Error("factory stub LLM not seen as stub")
	}
	if !IsStub(NewStubLLMProvider()) {
		t.Error("bare stub not seen as stub")
	}
	if !IsStub(recordingLLM{NewStubLLMProvider()}) {
		t.Error("recorder-wrapped stub not seen as stub")
	}
	if IsStub(nil) {
		t.Error("nil seen as stub")
	}
	if IsStub(recordingLLM{failedLLM{}}) {
		t.Error("wrapped non-stub seen as stub")
	}
}

type failedLLM struct{ LLMProvider }
