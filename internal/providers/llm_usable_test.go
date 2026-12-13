package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

type liveLLM struct{}

func (liveLLM) Generate(context.Context, string) (string, error) { return "ok", nil }
func (liveLLM) Name() string                                     { return "live" }

type unavailableLLM struct {
	LLMProvider
	failed
}

func (u unavailableLLM) Name() string { return u.failed.Name() }

func TestLLMUsable(t *testing.T) {
	down := unavailableLLM{failed: failed{err: errors.New("no key")}}
	for name, c := range map[string]struct {
		p    LLMProvider
		want bool
	}{
		"nil":            {nil, false},
		"stub":           {NewStubLLMProvider(), false},
		"factory stub":   {NewFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: "stub"}}, nil).LLM(), false},
		"failed":         {down, false},
		"wrapped failed": {recordingLLM{down}, false},
		"live":           {liveLLM{}, true},
		"wrapped live":   {recordingLLM{liveLLM{}}, true},
	} {
		if got := LLMUsable(c.p); got != c.want {
			t.Errorf("%s: LLMUsable = %v, want %v", name, got, c.want)
		}
	}
}
