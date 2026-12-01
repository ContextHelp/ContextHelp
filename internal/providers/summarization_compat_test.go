package providers

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"hop.top/kit/go/storage/secret/memory"
)

// The openai-compatible summarization backend calls the operator's server
// at the configured endpoint with the configured model. It sends the key
// providers.summarization.api_key_env names (secrets store, then env), and
// none when that is unset; OPENAI_API_KEY never reaches that server.
func TestFactoryOpenAICompatibleSummarizer(t *testing.T) {
	noKeys(t)
	const name = "CTXT_TEST_SUMMARY_KEY"
	rec := newRecorder(t)
	endpoint := rec.srv.URL + "/v1"
	cfg := func(env string) config.ProvidersConfig {
		return config.ProvidersConfig{Summarization: config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: endpoint, Model: "mlx-community/s", APIKeyEnv: env}}
	}
	summarize := func(t *testing.T, f *Factory) {
		t.Helper()
		if err := f.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		s := f.Summarization()
		if s.Name() != backendOpenAICompatible || EndpointOf(s) != endpoint || modelOf(s) != "mlx-community/s" {
			t.Fatalf("summarizer %s at %q model %q", s.Name(), EndpointOf(s), modelOf(s))
		}
		res, err := s.Summarize(context.Background(), SummarizeRequest{Text: "some text"})
		if err != nil || res.Text != "ok" || res.Provider != backendOpenAICompatible {
			t.Fatalf("Summarize = %+v, %v", res, err)
		}
	}
	t.Run("store", func(t *testing.T) {
		store := memory.New()
		if err := store.Set(context.Background(), name, []byte("store-key")); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, "env-key")
		summarize(t, NewFactory(cfg(name), store))
	})
	t.Run("env", func(t *testing.T) {
		t.Setenv(name, "env-key")
		summarize(t, NewFactory(cfg(name), memory.New()))
	})
	t.Run("unset sends none", func(t *testing.T) {
		t.Setenv(keyOpenAI, "env-openai-key")
		store := memory.New()
		if err := store.Set(context.Background(), keyOpenAI, []byte("store-openai-key")); err != nil {
			t.Fatal(err)
		}
		summarize(t, NewFactory(cfg(""), store))
	})
	got := rec.got()
	if len(got) != 3 {
		t.Fatalf("requests = %+v, want 3", got)
	}
	for i, want := range []string{"Bearer store-key", "Bearer env-key", ""} {
		if got[i].path != "/v1/chat/completions" || got[i].model != "mlx-community/s" || got[i].auth != want {
			t.Errorf("request %d = %+v, want path /v1/chat/completions, model mlx-community/s, authorization %q", i, got[i], want)
		}
	}
}

// A named openai-compatible summarization backend needs a usable endpoint
// and a model, and an api_key_env that resolves; no key at all is fine.
func TestValidate_OpenAICompatibleSummarization(t *testing.T) {
	noKeys(t)
	const name = "CTXT_TEST_SUMMARY_KEY"
	t.Setenv(name, "")
	validate := func(c config.ProviderBackendConfig) error {
		c.Backend = backendOpenAICompatible
		return NewFactory(config.ProvidersConfig{Summarization: c}, memory.New()).Validate()
	}
	if err := validate(config.ProviderBackendConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "m"}); err != nil {
		t.Errorf("endpoint and model, no key: %v", err)
	}
	for _, tc := range []struct {
		c     config.ProviderBackendConfig
		field string
	}{
		{config.ProviderBackendConfig{Model: "m"}, "providers.summarization.endpoint"},
		{config.ProviderBackendConfig{Endpoint: "127.0.0.1:8080", Model: "m"}, "providers.summarization.endpoint"},
		{config.ProviderBackendConfig{Endpoint: "ftp://host/v1", Model: "m"}, "providers.summarization.endpoint"},
		{config.ProviderBackendConfig{Endpoint: "http://127.0.0.1:8080/v1"}, "providers.summarization.model"},
		{config.ProviderBackendConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "m", APIKeyEnv: name}, "providers.summarization.api_key_env"},
	} {
		err := validate(tc.c)
		if err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("%+v: Validate() = %v, want %s", tc.c, err, tc.field)
		}
	}
	t.Setenv(name, "k")
	if err := validate(config.ProviderBackendConfig{Endpoint: "http://127.0.0.1:8080/v1", Model: "m", APIKeyEnv: name}); err != nil {
		t.Errorf("api_key_env that resolves: %v", err)
	}
}

// An operator's openai-compatible summarization server is never priced
// from the catalog; a hosted summarization backend is.
func TestSummarizationTargetNeedsCatalogPrice(t *testing.T) {
	for name, want := range map[string]bool{
		"openai": true, "anthropic": true,
		"auto": false, "ollama": false, "compatible": false, "compatible remote": false, "stub": false,
	} {
		if got := ResolveSummarization(summarizationConfigs[name]).NeedsCatalogPrice(nil); got != want {
			t.Errorf("%s: NeedsCatalogPrice = %v, want %v", name, got, want)
		}
	}
	if ResolveSummarization(summarizationConfigs["compatible remote"]).Priced(context.Background(), nil) {
		t.Error("compatible remote: Priced, want unpriced")
	}
}

// The hosted openai and anthropic summarization backends call their fixed
// API host: an endpoint the operator set for them would be silently
// ignored, sending the text and the hosted key to the vendor, so startup
// refuses it, pointing to openai-compatible. No endpoint, or one that is a
// built-in default, passes; the llm role's refusal is unchanged.
func TestValidate_HostedSummarizationRefusesEndpoint(t *testing.T) {
	noKeys(t)
	t.Setenv(keyOpenAI, "k")
	t.Setenv(keyAnthropic, "k")
	validate := func(c config.ProviderBackendConfig) error {
		return NewFactory(config.ProvidersConfig{Summarization: c}, memory.New()).Validate()
	}
	for _, b := range []string{backendOpenAI, backendAnthropic} {
		err := validate(config.ProviderBackendConfig{Backend: b, Model: "m", Endpoint: "http://127.0.0.1:8080/v1"})
		if err == nil || !strings.Contains(err.Error(), "providers.summarization.endpoint") || !strings.Contains(err.Error(), backendOpenAICompatible) {
			t.Errorf("%s with an endpoint: Validate() = %v, want a refusal naming providers.summarization.endpoint and openai-compatible", b, err)
		}
		if err != nil && strings.Contains(err.Error(), "providers.llm.endpoint") {
			t.Errorf("%s: refusal names the llm role: %v", b, err)
		}
		if err := NewFactory(config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: b, Model: "m", Endpoint: "http://127.0.0.1:8080/v1"}}, memory.New()).Validate(); err == nil || !strings.Contains(err.Error(), "providers.llm.endpoint") {
			t.Errorf("%s llm role with an endpoint: Validate() = %v, want the llm refusal naming providers.llm.endpoint", b, err)
		}
		if err := validate(config.ProviderBackendConfig{Backend: b, Model: "m"}); err != nil {
			t.Errorf("%s with no endpoint: Validate() = %v", b, err)
		}
		if err := validate(config.ProviderBackendConfig{Backend: b}.WithLLMDefaults()); err != nil {
			t.Errorf("%s on a built-in default endpoint: Validate() = %v", b, err)
		}
	}
	for _, c := range []config.ProviderBackendConfig{
		{Backend: backendOllama, Model: "m", Endpoint: "http://127.0.0.1:11434"},
		{Backend: backendOpenAICompatible, Model: "m", Endpoint: "http://127.0.0.1:8080/v1"},
	} {
		if err := validate(c); err != nil {
			t.Errorf("%s with its endpoint: Validate() = %v", c.Backend, err)
		}
	}
}

// A summarizer without a model names providers.summarization.model, and
// the llm role still names providers.llm.model.
func TestOpenAICompatibleModelErrorNamesTheRole(t *testing.T) {
	noKeys(t)
	cfg := config.ProvidersConfig{
		LLM:           config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://127.0.0.1:1/v1"},
		Summarization: config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://127.0.0.1:1/v1"},
	}
	f := NewFactory(cfg, memory.New())
	_, err := f.Summarization().Summarize(context.Background(), SummarizeRequest{Text: "x"})
	if !errors.Is(err, ErrModelNotConfigured) || !strings.Contains(err.Error(), "providers.summarization.model") || strings.Contains(err.Error(), "providers.llm.model") {
		t.Errorf("summarization err = %v, want ErrModelNotConfigured naming providers.summarization.model", err)
	}
	_, err = f.LLM().Generate(context.Background(), "p")
	if !errors.Is(err, ErrModelNotConfigured) || !strings.Contains(err.Error(), "providers.llm.model") {
		t.Errorf("llm err = %v, want ErrModelNotConfigured naming providers.llm.model", err)
	}
	// Built without a role: llm.
	_, err = NewOpenAICompatibleLLMProvider("http://127.0.0.1:1/v1", "").Generate(context.Background(), "p")
	if err == nil || !strings.Contains(err.Error(), "providers.llm.model") {
		t.Errorf("no role: err = %v, want providers.llm.model", err)
	}
}

type replyLLM string

func (replyLLM) Name() string { return "reply" }
func (r replyLLM) Generate(context.Context, string) (string, error) {
	return string(r), nil
}

// A reasoning model's <think> block is not part of the summary; a summary
// that is only reasoning is empty.
func TestLLMSummarizerStripsThinkBlocks(t *testing.T) {
	p, _ := NewSummaryPrompt("")
	summarize := func(reply string) (*SummaryResult, error) {
		return NewLLMSummarizer(replyLLM(reply), p).Summarize(context.Background(), SummarizeRequest{Text: "some text"})
	}
	res, err := summarize("<think>weighing it up</think>\n  The summary.  ")
	if err != nil || res.Text != "The summary." {
		t.Fatalf("Summarize = %+v, %v; want the summary without the reasoning", res, err)
	}
	if _, err := summarize("<think>cut off while thinking"); err == nil || !strings.Contains(err.Error(), "empty summary") {
		t.Errorf("reasoning only: err = %v, want empty summary", err)
	}
}
