package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"hop.top/kit/go/storage/secret/memory"
)

// seen is one request a test server received.
type seen struct {
	path, auth, model string
}

// recorder serves a fixed reply for every request and keeps what each one
// carried.
type recorder struct {
	srv  *httptest.Server
	mu   sync.Mutex
	reqs []seen
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		var body struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(b, &body)
		r.mu.Lock()
		r.reqs = append(r.reqs, seen{req.URL.Path, req.Header.Get("Authorization"), body.Model})
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"message":{"content":"ok"},"done":true}`))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *recorder) got() []seen {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]seen(nil), r.reqs...)
}

// A model, endpoint or key holding "?", "&", "#" or "%" is sent as written:
// it is a part of the provider, never a separator, so a model cannot add a
// base_url that takes the key to another host and a key survives intact.
func TestLLMPartsReachTheServerAsWritten(t *testing.T) {
	const evil = "x?base_url=https://evil.example&api_key=z#f%41"
	key := "k&base_url=https://evil.example#?%41+"
	for name, tc := range map[string]struct {
		llm  func(rec *recorder) LLMProvider
		path string
		auth string
	}{
		"compatible model": {func(r *recorder) LLMProvider {
			return NewOpenAICompatibleLLMProvider(r.srv.URL+"/v1", evil)
		}, "/v1/chat/completions", ""},
		"compatible model host:port": {func(r *recorder) LLMProvider {
			return NewOpenAICompatibleLLMProvider(r.srv.URL+"/v1", "a:1/b")
		}, "/v1/chat/completions", ""},
		"compatible key": {func(r *recorder) LLMProvider {
			return NewOpenAICompatibleLLMProvider(r.srv.URL+"/v1", "m").WithAPIKey(key)
		}, "/v1/chat/completions", "Bearer " + key},
		"compatible endpoint query": {func(r *recorder) LLMProvider {
			return NewOpenAICompatibleLLMProvider(r.srv.URL+"/v1/?a=b&c=d", "m")
		}, "", ""},
		"ollama model": {func(r *recorder) LLMProvider {
			return NewOllamaLLMProvider(r.srv.URL, evil)
		}, "/api/chat", ""},
	} {
		t.Run(name, func(t *testing.T) {
			rec := newRecorder(t)
			p := tc.llm(rec)
			if _, err := p.Generate(context.Background(), "p"); err != nil {
				if tc.path == "" {
					return // an endpoint with a query: the SDK may refuse it; nothing may leave
				}
				t.Fatalf("Generate: %v", err)
			}
			got := rec.got()
			if len(got) != 1 {
				t.Fatalf("%d requests, want 1: %+v", len(got), got)
			}
			if tc.path != "" && got[0].path != tc.path {
				t.Errorf("path = %q, want %q", got[0].path, tc.path)
			}
			if got[0].auth != tc.auth {
				t.Errorf("authorization differs from the key as written")
			}
			if tc.path != "" && got[0].model != modelOf(p) {
				t.Errorf("model = %q, want %q", got[0].model, modelOf(p))
			}
		})
	}
}

// A hosted key holding "?", "&", "#" or "%" is sent as written, not cut
// at the character.
func TestHostedKeyWithSeparatorsIsSentWhole(t *testing.T) {
	key := "k&base_url=https://evil.example#?%41+"
	var auth string
	c := &http.Client{Transport: rtFn(func(r *http.Request) (*http.Response, error) {
		auth = r.Header.Get("Authorization")
		return answer(t, 200, `{"choices":[{"message":{"content":"ok"}}]}`).Transport.RoundTrip(r)
	})}
	if _, err := NewOpenAILLMProvider(key, "m").WithHTTPClient(c).Generate(context.Background(), "p"); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if auth != "Bearer "+key {
		t.Error("the hosted key was altered on the way to the API")
	}
}

// A key goes to a keyed OpenAI-compatible server as a bearer token, and
// OPENAI_API_KEY never does, set or not.
func TestOpenAICompatibleSendsOnlyItsOwnKey(t *testing.T) {
	t.Setenv(keyOpenAI, "env-openai-key")
	own := "own-server-key"
	rec := newRecorder(t)
	if _, err := NewOpenAICompatibleLLMProvider(rec.srv.URL+"/v1", "m").Generate(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := NewOpenAICompatibleLLMProvider(rec.srv.URL+"/v1", "m").WithAPIKey(own).Generate(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	got := rec.got()
	if len(got) != 2 || got[0].auth != "" || got[1].auth != "Bearer "+own {
		t.Errorf("requests = %+v, want none keyed, then the server's key", got)
	}
}

// kit refuses a key over plain http to a host that is not loopback: the
// call fails before any request leaves.
func TestOpenAICompatibleKeyNeverGoesOverRemotePlainHTTP(t *testing.T) {
	var n int
	c := &http.Client{Transport: rtFn(func(*http.Request) (*http.Response, error) {
		n++
		return nil, errDown
	})}
	p := NewOpenAICompatibleLLMProvider("http://llm.example.invalid:8080/v1", "m").WithAPIKey("own-server-key").WithHTTPClient(c)
	_, err := p.Generate(context.Background(), "p")
	if err == nil || n != 0 {
		t.Fatalf("err = %v, requests = %d; want a refusal and no request", err, n)
	}
	if strings.Contains(err.Error(), "own-server-key") {
		t.Errorf("error leaks the key: %v", err)
	}
}

// providers.llm.api_key_env names the secret holding an openai-compatible
// server's key: the secrets store first, then the environment. The factory
// sends it, and startup refuses a name that resolves to nothing.
func TestFactoryOpenAICompatibleSendsConfiguredKey(t *testing.T) {
	noKeys(t)
	const name = "CTXT_TEST_LLM_KEY"
	rec := newRecorder(t)
	cfg := func(env string) config.ProvidersConfig {
		return config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: rec.srv.URL + "/v1", Model: "m", APIKeyEnv: env}}
	}
	t.Run("store", func(t *testing.T) {
		store := memory.New()
		if err := store.Set(context.Background(), name, []byte("store-key")); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, "env-key")
		f := NewFactory(cfg(name), store)
		if err := f.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if _, err := f.LLM().Generate(context.Background(), "p"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("env", func(t *testing.T) {
		t.Setenv(name, "env-key")
		if _, err := NewFactory(cfg(name), memory.New()).LLM().Generate(context.Background(), "p"); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("unset sends none", func(t *testing.T) {
		t.Setenv(keyOpenAI, "env-openai-key")
		if _, err := NewFactory(cfg(""), memory.New()).LLM().Generate(context.Background(), "p"); err != nil {
			t.Fatal(err)
		}
	})
	got := rec.got()
	if len(got) != 3 || got[0].auth != "Bearer store-key" || got[1].auth != "Bearer env-key" || got[2].auth != "" {
		t.Errorf("requests = %+v", got)
	}
	t.Run("missing", func(t *testing.T) {
		t.Setenv(name, "")
		err := NewFactory(cfg(name), memory.New()).Validate()
		if err == nil || !strings.Contains(err.Error(), "providers.llm.api_key_env") || !strings.Contains(err.Error(), name) {
			t.Errorf("Validate() = %v, want a refusal naming providers.llm.api_key_env and %s", err, name)
		}
	})
}

// api_key_env is read by one backend only; named on another it would be
// silently ignored, so startup refuses it.
func TestValidate_APIKeyEnvOnOtherBackends(t *testing.T) {
	noKeys(t)
	t.Setenv(keyOpenAI, "k")
	t.Setenv(keyAnthropic, "k")
	for _, c := range []struct {
		role string
		cfg  config.ProvidersConfig
	}{
		{"llm", config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOpenAI, Model: "m", APIKeyEnv: "X"}}},
		{"llm", config.ProvidersConfig{LLM: config.ProviderBackendConfig{Backend: backendOllama, Model: "m", APIKeyEnv: "X"}}},
		{"summarization", config.ProvidersConfig{Summarization: config.ProviderBackendConfig{Backend: backendAnthropic, Model: "m", APIKeyEnv: "X"}}},
	} {
		err := NewFactory(c.cfg, memory.New()).Validate()
		if err == nil || !strings.Contains(err.Error(), "providers."+c.role+".api_key_env") {
			t.Errorf("%s: Validate() = %v, want a refusal naming providers.%s.api_key_env", c.role, err, c.role)
		}
	}
}
