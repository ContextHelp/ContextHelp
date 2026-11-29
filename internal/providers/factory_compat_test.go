package providers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"hop.top/kit/go/storage/secret/memory"
)

// A named openai-compatible backend needs a usable endpoint and a model,
// never a key; the hosted openai backend still refuses to start without
// its key.
func TestValidate_OpenAICompatible(t *testing.T) {
	noKeys(t)
	compat := func(endpoint, model string) config.ProvidersConfig {
		return config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: endpoint, Model: model}}
	}
	if err := NewFactory(compat("http://127.0.0.1:8080/v1", "mlx-community/m"), memory.New()).Validate(); err != nil {
		t.Errorf("endpoint and model, no key: %v", err)
	}
	for _, tc := range []struct{ endpoint, model, field string }{
		{"", "m", "providers.llm.endpoint"},
		{"127.0.0.1:8080", "m", "providers.llm.endpoint"},
		{"ftp://host/v1", "m", "providers.llm.endpoint"},
		{"http://127.0.0.1:8080/v1", "", "providers.llm.model"},
	} {
		err := NewFactory(compat(tc.endpoint, tc.model), memory.New()).Validate()
		if err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("endpoint %q model %q: Validate() = %v, want %s", tc.endpoint, tc.model, err, tc.field)
		}
	}
	hosted := config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAI, Endpoint: "http://127.0.0.1:8080/v1"}}
	if err := NewFactory(hosted, memory.New()).Validate(); err == nil || !strings.Contains(err.Error(), keyOpenAI) {
		t.Errorf("hosted openai with no key: Validate() = %v", err)
	}
}

// The built-in endpoint and model are Ollama's: an openai-compatible
// backend left on either refuses to start rather than call Ollama's port.
// The same values, set by the operator, are theirs to choose.
func TestValidate_OpenAICompatibleRefusesBuiltinDefaults(t *testing.T) {
	noKeys(t)
	validate := func(c config.ProviderBackendConfig) error {
		return NewFactory(config.ProvidersConfig{LLM: c}, memory.New()).Validate()
	}
	for _, tc := range []struct {
		name  string
		cfg   config.ProviderBackendConfig
		field string
	}{
		{"neither set", config.ProviderBackendConfig{Backend: backendOpenAICompatible}.WithLLMDefaults(), "providers.llm.endpoint"},
		{"model only", config.ProviderBackendConfig{Backend: backendOpenAICompatible, Model: "mlx-community/m"}.WithLLMDefaults(), "providers.llm.endpoint"},
		{"endpoint only", config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://127.0.0.1:8080/v1"}.WithLLMDefaults(), "providers.llm.model"},
	} {
		err := validate(tc.cfg)
		if err == nil || !strings.Contains(err.Error(), tc.field) || !strings.Contains(err.Error(), "its own") {
			t.Errorf("%s: Validate() = %v, want a %s error naming its own server", tc.name, err, tc.field)
		}
	}
	set := config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://localhost:11434", Model: config.DefaultLLMModel}.WithLLMDefaults()
	if err := validate(set); err != nil {
		t.Errorf("default values set by the operator: %v", err)
	}
	ollama := config.ProviderBackendConfig{Backend: backendOllama}.WithLLMDefaults()
	if err := validate(ollama); err != nil {
		t.Errorf("ollama on the built-in defaults: %v", err)
	}
}

// The factory builds the compatible provider at the configured endpoint
// and model, and the OpenAI key never reaches that server, even when set.
func TestFactoryOpenAICompatibleSendsNoKey(t *testing.T) {
	var path, auth, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := new(strings.Builder)
		_, _ = io.Copy(b, r.Body)
		path, auth, body = r.URL.Path, r.Header.Get("Authorization"), b.String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"local"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(srv.Close)
	store := memory.New()
	if err := store.Set(context.Background(), keyOpenAI, []byte("sk-secret")); err != nil {
		t.Fatal(err)
	}
	t.Setenv(keyOpenAI, "sk-env-secret")
	cfg := config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: srv.URL + "/v1", Model: "mlx-community/m"}}
	llm := NewFactory(cfg, store).LLM()
	if llm.Name() != backendOpenAICompatible || EndpointOf(llm) != srv.URL+"/v1" || modelOf(llm) != "mlx-community/m" {
		t.Fatalf("provider %s at %q model %q", llm.Name(), EndpointOf(llm), modelOf(llm))
	}
	out, err := llm.Generate(context.Background(), "p")
	if err != nil || out != "local" {
		t.Fatalf("out %q, err %v", out, err)
	}
	if path != "/v1/chat/completions" || auth != "" || !strings.Contains(body, `"mlx-community/m"`) {
		t.Errorf("path %q, authorization %q, body %s", path, auth, body)
	}
}

// The hosted openai and anthropic backends call their fixed API host: an
// endpoint the operator set for them would be silently ignored, so it is
// refused at startup, pointing to openai-compatible. The built-in default
// endpoint is not the operator's and passes.
func TestValidate_HostedLLMRefusesEndpoint(t *testing.T) {
	noKeys(t)
	t.Setenv(keyOpenAI, "k")
	t.Setenv(keyAnthropic, "k")
	validate := func(c config.ProviderBackendConfig) error {
		return NewFactory(config.ProvidersConfig{LLM: c}, memory.New()).Validate()
	}
	for _, b := range []string{backendOpenAI, backendAnthropic} {
		err := validate(config.ProviderBackendConfig{Backend: b, Model: "m", Endpoint: "http://127.0.0.1:8080/v1"})
		if err == nil || !strings.Contains(err.Error(), "providers.llm.endpoint") || !strings.Contains(err.Error(), backendOpenAICompatible) {
			t.Errorf("%s with an endpoint: Validate() = %v, want a refusal naming providers.llm.endpoint and openai-compatible", b, err)
		}
		if err := validate(config.ProviderBackendConfig{Backend: b}.WithLLMDefaults()); err != nil {
			t.Errorf("%s on the built-in endpoint: Validate() = %v", b, err)
		}
		if err := validate(config.ProviderBackendConfig{Backend: b, Model: "m"}); err != nil {
			t.Errorf("%s with no endpoint: Validate() = %v", b, err)
		}
	}
}
