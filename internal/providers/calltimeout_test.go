package providers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/storage/secret/memory"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/providers/vision"
)

// deadlineClient is an HTTP client that refuses every request with a 400
// (never retried, so no backoff) and records how long each request had
// left before its deadline (0: none).
type deadlineClient struct {
	mu   sync.Mutex
	left []time.Duration
}

func (d *deadlineClient) client() *http.Client {
	return &http.Client{Transport: rtFn(func(r *http.Request) (*http.Response, error) {
		var left time.Duration
		if dl, ok := r.Context().Deadline(); ok {
			left = time.Until(dl)
		}
		d.mu.Lock()
		d.left = append(d.left, left)
		d.mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":"no"}`)),
			Request:    r,
		}, nil
	})}
}

func (d *deadlineClient) only(t *testing.T) time.Duration {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	require.Len(t, d.left, 1, "requests")
	return d.left[0]
}

// assertAbout checks a recorded time-to-deadline is want, less the few
// moments the call took to reach the transport.
func assertAbout(t *testing.T, want, got time.Duration) {
	t.Helper()
	assert.True(t, got <= want && got > want-5*time.Second, "deadline in %s, want about %s", got, want)
}

// timedRoles calls each role whose calls carry a deadline, through a
// factory built from cfg with every request going to c.
// sdkCap, when set, is a bound of the backend's own SDK under ours: the
// Anthropic SDK gives a non-streaming request at most 10m, and kit offers
// no option to lift it.
type timedRole struct {
	set    func(*config.ProvidersConfig, time.Duration)
	call   func(context.Context, *Factory)
	sdkCap time.Duration
}

var timedRoles = map[string]timedRole{
	"llm ollama": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.LLM = config.ProviderBackendConfig{Backend: backendOllama, Endpoint: "http://10.9.9.9:11434", Model: "m", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) { _, _ = f.LLM().Generate(ctx, "p") },
	},
	"llm openai-compatible": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.LLM = config.ProviderBackendConfig{Backend: backendOpenAICompatible, Endpoint: "http://10.9.9.9:8080/v1", Model: "m", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) { _, _ = f.LLM().Generate(ctx, "p") },
	},
	"llm openai": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.LLM = config.ProviderBackendConfig{Backend: backendOpenAI, Model: "g", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) { _, _ = f.LLM().Generate(ctx, "p") },
	},
	"llm anthropic": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.LLM = config.ProviderBackendConfig{Backend: backendAnthropic, Model: "c", Timeout: d}
		},
		call:   func(ctx context.Context, f *Factory) { _, _ = f.LLM().Generate(ctx, "p") },
		sdkCap: 10 * time.Minute,
	},
	"summarization ollama": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.Summarization = config.ProviderBackendConfig{Backend: backendOllama, Endpoint: "http://10.9.9.9:11434", Model: "m", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) {
			_, _ = f.Summarization().Summarize(ctx, SummarizeRequest{Text: "t"})
		},
	},
	"summarization openai": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.Summarization = config.ProviderBackendConfig{Backend: backendOpenAI, Model: "g", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) {
			_, _ = f.Summarization().Summarize(ctx, SummarizeRequest{Text: "t"})
		},
	},
	"summarization anthropic": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.Summarization = config.ProviderBackendConfig{Backend: backendAnthropic, Model: "c", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) {
			_, _ = f.Summarization().Summarize(ctx, SummarizeRequest{Text: "t"})
		},
		sdkCap: 10 * time.Minute,
	},
	"vision openai": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.Vision = config.ProviderBackendConfig{Backend: backendOpenAI, Model: "g", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) { _, _ = f.Vision().Analyze(ctx, []byte("img"), "image/png") },
	},
	"vision ollama": {
		set: func(p *config.ProvidersConfig, d time.Duration) {
			p.Vision = config.ProviderBackendConfig{Backend: backendOllama, Endpoint: "http://10.9.9.9:11434", Model: "m", Timeout: d}
		},
		call: func(ctx context.Context, f *Factory) { _, _ = f.Vision().Analyze(ctx, []byte("img"), "image/png") },
	},
}

// want is the bound a call of r sees when ours is d.
func (r timedRole) want(d time.Duration) time.Duration {
	if r.sdkCap > 0 && r.sdkCap < d {
		return r.sdkCap
	}
	return d
}

func timedFactory(t *testing.T, set func(*config.ProvidersConfig, time.Duration), d time.Duration, c *http.Client) *Factory {
	t.Helper()
	t.Setenv(keyOpenAI, "k")
	t.Setenv(keyAnthropic, "k")
	var cfg config.ProvidersConfig
	set(&cfg, d)
	return NewFactory(cfg, memory.New()).WithHTTPClient(c)
}

// With no timeout configured, each call is bounded by the 10m default.
func TestCallTimeout_Default(t *testing.T) {
	for name, r := range timedRoles {
		t.Run(name, func(t *testing.T) {
			dc := &deadlineClient{}
			r.call(context.Background(), timedFactory(t, r.set, 0, dc.client()))
			assertAbout(t, 10*time.Minute, dc.only(t))
		})
	}
}

// providers.<role>.timeout bounds each call of that role.
func TestCallTimeout_Configured(t *testing.T) {
	for name, r := range timedRoles {
		t.Run(name, func(t *testing.T) {
			dc := &deadlineClient{}
			r.call(context.Background(), timedFactory(t, r.set, 45*time.Minute, dc.client()))
			assertAbout(t, r.want(45*time.Minute), dc.only(t))
		})
	}
}

// A run's timeout (WithCallTimeout) wins over the configured one, longer
// or shorter.
func TestCallTimeout_RunBeatsConfig(t *testing.T) {
	for name, r := range timedRoles {
		for _, run := range []time.Duration{90 * time.Minute, 3 * time.Minute} {
			t.Run(name+"/"+run.String(), func(t *testing.T) {
				dc := &deadlineClient{}
				ctx := WithCallTimeout(context.Background(), run)
				r.call(ctx, timedFactory(t, r.set, 45*time.Minute, dc.client()))
				assertAbout(t, r.want(run), dc.only(t))
			})
		}
	}
}

func TestWithCallTimeout_NonPositiveIsUnset(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		_, ok := CallTimeoutOf(WithCallTimeout(context.Background(), d))
		assert.False(t, ok, "%s", d)
	}
}

// slowServer answers no request until the request is abandoned (or the
// test ends): a model that is still thinking.
func slowServer(t *testing.T) *httptest.Server {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(func() { close(done); srv.Close() })
	return srv
}

// The deadline cancels a call to a server that does not answer in time,
// and the error names the bound to raise.
func TestCallTimeout_CancelsSlowServer(t *testing.T) {
	srv := slowServer(t)
	const bound = 50 * time.Millisecond
	calls := map[string]func(context.Context) error{
		"llm configured": func(ctx context.Context) error {
			_, err := NewOllamaLLMProvider(srv.URL, "m").WithTimeout(bound).Generate(ctx, "p")
			return err
		},
		"llm run": func(ctx context.Context) error {
			_, err := NewOpenAICompatibleLLMProvider(srv.URL+"/v1", "m").WithTimeout(time.Hour).Generate(WithCallTimeout(ctx, bound), "p")
			return err
		},
		"summarization": func(ctx context.Context) error {
			p, err := NewSummaryPrompt("")
			require.NoError(t, err)
			_, err = NewOllamaSummarizer(srv.URL, "m", p).WithTimeout(bound).Summarize(ctx, SummarizeRequest{Text: "t"})
			return err
		},
		"vision": func(ctx context.Context) error {
			f := NewFactory(config.ProvidersConfig{Vision: config.ProviderBackendConfig{Backend: backendOllama, Endpoint: srv.URL, Model: "m", Timeout: time.Hour}}, memory.New()).WithHTTPClient(srv.Client())
			_, err := f.Vision().Analyze(WithCallTimeout(ctx, bound), []byte("img"), "image/png")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			err := call(context.Background())
			require.Error(t, err)
			assert.Less(t, time.Since(start), 5*time.Second, "the call outlived its deadline")
			var te *CallTimeoutError
			require.True(t, errors.As(err, &te), "%v", err)
			assert.Equal(t, bound, te.Timeout)
			assert.Contains(t, err.Error(), "timed out after 50ms")
		})
	}
}

// A caller that cancels its own context gets its cancellation back, not
// a timeout to raise.
func TestCallTimeout_CallerCancelIsNotATimeout(t *testing.T) {
	srv := slowServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := NewOllamaLLMProvider(srv.URL, "m").Generate(ctx, "p")
	require.Error(t, err)
	var te *CallTimeoutError
	assert.False(t, errors.As(err, &te), "%v", err)
}

// The timeout error names the role of the call and the setting to raise:
// the config key of that role, or --llm-timeout when the run set the bound.
func TestCallTimeout_ErrorNamesRoleAndSource(t *testing.T) {
	srv := slowServer(t)
	const bound = 50 * time.Millisecond
	p, err := NewSummaryPrompt("")
	require.NoError(t, err)
	vis := func(timeout time.Duration) vision.Provider {
		f := NewFactory(config.ProvidersConfig{Vision: config.ProviderBackendConfig{Backend: backendOllama, Endpoint: srv.URL, Model: "m", Timeout: timeout}}, memory.New()).WithHTTPClient(srv.Client())
		return f.Vision()
	}
	for name, tc := range map[string]struct {
		call func(context.Context) error
		want string
		not  string
	}{
		"llm config": {func(ctx context.Context) error {
			_, err := NewOllamaLLMProvider(srv.URL, "m").WithTimeout(bound).Generate(ctx, "p")
			return err
		}, "raise providers.llm.timeout", ""},
		"summarization config": {func(ctx context.Context) error {
			_, err := NewOllamaSummarizer(srv.URL, "m", p).WithTimeout(bound).Summarize(ctx, SummarizeRequest{Text: "t"})
			return err
		}, "raise providers.summarization.timeout", ""},
		"openai summarization role": {func(ctx context.Context) error {
			_, err := NewOpenAICompatibleLLMProvider(srv.URL+"/v1", "m").WithRole("summarization").WithTimeout(bound).Generate(ctx, "p")
			return err
		}, "raise providers.summarization.timeout", "providers.llm"},
		"vision config": {func(ctx context.Context) error {
			_, err := vis(bound).Analyze(ctx, []byte("img"), "image/png")
			return err
		}, "raise providers.vision.timeout", ""},
		"run flag": {func(ctx context.Context) error {
			_, err := NewOllamaLLMProvider(srv.URL, "m").WithTimeout(time.Hour).Generate(WithCallTimeout(ctx, bound), "p")
			return err
		}, "raise --llm-timeout", "providers."},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.call(context.Background())
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			if tc.not != "" {
				assert.NotContains(t, err.Error(), tc.not)
			}
			assert.NotContains(t, err.Error(), "<role>")
		})
	}
}
