package providers

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"hop.top/kit/go/storage/secret/memory"
)

// sentinelDefaultTransport replaces http.DefaultTransport, for the test,
// with one that answers every request itself with body and counts them.
// The binaries wrap http.DefaultTransport (the --offline guard, the
// banner) before any provider runs, so the wrapper is never an
// *http.Transport.
func sentinelDefaultTransport(t *testing.T, body string) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	prev, prevClient := http.DefaultTransport, http.DefaultClient.Transport
	http.DefaultTransport = rtFn(func(r *http.Request) (*http.Response, error) {
		n.Add(1)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    r,
		}, nil
	})
	http.DefaultClient.Transport = nil
	t.Cleanup(func() { http.DefaultTransport, http.DefaultClient.Transport = prev, prevClient })
	return &n
}

// shortCtx bounds a test call: a request that misses the sentinel
// transport fails fast instead of waiting on a real dial.
func shortCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// A factory with no injected client sends LLM calls through
// http.DefaultTransport as it is at request time, whatever wraps it:
// proxy settings, the --offline guard and the test guard all apply.
func TestFactoryLLMUsesDefaultTransport(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  config.ProviderBackendConfig
		key  string
		body string
	}{
		{"ollama", config.ProviderBackendConfig{Backend: backendOllama, Endpoint: "http://10.9.9.9:11434", Model: "m"}, "",
			`{"message":{"role":"assistant","content":"via default"},"done":true}`},
		{"openai", config.ProviderBackendConfig{Backend: backendOpenAI, Model: "gpt-x"}, keyOpenAI,
			`{"choices":[{"message":{"content":"via default"}}]}`},
		{"anthropic", config.ProviderBackendConfig{Backend: backendAnthropic, Model: "claude-x"}, keyAnthropic,
			`{"content":[{"type":"text","text":"via default"}]}`},
		{"openai-compatible", config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://10.9.9.9:8080/v1", Model: "m"}, "",
			`{"choices":[{"message":{"content":"via default"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := sentinelDefaultTransport(t, tc.body)
			store := memory.New()
			if tc.key != "" {
				t.Setenv(tc.key, "k")
			}
			out, err := NewFactory(config.ProvidersConfig{LLM: tc.cfg}, store).LLM().Generate(shortCtx(t), "p")
			if err != nil || out != "via default" {
				t.Fatalf("Generate = %q, %v", out, err)
			}
			if n.Load() != 1 {
				t.Fatalf("%d requests reached http.DefaultTransport, want 1", n.Load())
			}
		})
	}
}

// Swapping http.DefaultTransport after a first call still takes effect:
// the transport is read per request, never captured once.
func TestLLMDefaultTransportReadPerRequest(t *testing.T) {
	p := NewOllamaLLMProvider("http://10.9.9.9:11434", "m")
	body := `{"message":{"role":"assistant","content":"x"},"done":true}`
	first := sentinelDefaultTransport(t, body)
	if _, err := p.Generate(shortCtx(t), "p"); err != nil || first.Load() != 1 {
		t.Fatalf("first: err %v, %d requests", err, first.Load())
	}
	second := sentinelDefaultTransport(t, body)
	if _, err := p.Generate(shortCtx(t), "p"); err != nil || second.Load() != 1 {
		t.Fatalf("second: err %v, %d requests reached the new transport", err, second.Load())
	}
}

// A call through the default transport still carries the per-call deadline:
// with no dial bound of its own, the context bounds a hung backend.
func TestLLMDefaultTransportCallHasDeadline(t *testing.T) {
	var deadline atomic.Bool
	prev := http.DefaultTransport
	http.DefaultTransport = rtFn(func(r *http.Request) (*http.Response, error) {
		_, ok := r.Context().Deadline()
		deadline.Store(ok)
		return nil, errDown
	})
	t.Cleanup(func() { http.DefaultTransport = prev })
	_, _ = NewOllamaLLMProvider("http://10.9.9.9:11434", "m").Generate(context.Background(), "p")
	if !deadline.Load() {
		t.Error("request through the default transport has no deadline")
	}
}
