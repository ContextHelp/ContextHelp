package providers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// answer serves one fixed status and body for every request.
func answer(t *testing.T, status int, body string) *http.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &http.Client{Transport: rewrite{to: srv.URL}}
}

// rewrite sends every request to the test server, whatever its URL: the
// hosted clients call fixed API hosts.
type rewrite struct{ to string }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	u := *req.URL
	target, _ := http.NewRequest(req.Method, r.to+u.Path, req.Body)
	target.Header = req.Header
	return http.DefaultTransport.RoundTrip(target.WithContext(req.Context()))
}

// An LLM client turns a non-2xx answer into an error, with the status and a
// short excerpt, and a 200 with an empty reply stays a nil error and an
// empty reply: those are different facts, and the job treats them so.
func TestLLMClientsAnswerStatus(t *testing.T) {
	type client struct {
		name string
		gen  func(c *http.Client) func(context.Context, string) (string, error)
		ok   string // a normal 200 body
		// empty is a 200 whose reply is empty.
		empty string
		// unavailable is a 503 whose JSON has no error field.
		unavailable string
	}
	clients := []client{
		{"ollama",
			func(c *http.Client) func(context.Context, string) (string, error) {
				return NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c).Generate
			},
			`{"message":{"role":"assistant","content":"hello"},"done":true}`, `{"message":{"role":"assistant","content":""},"done":true}`, `{"message":"service unavailable"}`},
		{"openai",
			func(c *http.Client) func(context.Context, string) (string, error) {
				return NewOpenAILLMProvider("k", "m").WithHTTPClient(c).Generate
			},
			`{"choices":[{"message":{"content":"hello"}}]}`, `{"choices":[{"message":{"content":""}}]}`, `{"message":"service unavailable"}`},
		{"anthropic",
			func(c *http.Client) func(context.Context, string) (string, error) {
				return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c).Generate
			},
			`{"content":[{"type":"text","text":"hello"}]}`, `{"content":[{"type":"text","text":""}]}`, `{"message":"service unavailable"}`},
	}
	for _, c := range clients {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			if out, err := c.gen(answer(t, 200, c.ok))(ctx, "p"); err != nil || out != "hello" {
				t.Errorf("200 normal = %q, %v", out, err)
			}
			if out, err := c.gen(answer(t, 200, c.empty))(ctx, "p"); err != nil || out != "" {
				t.Errorf("200 empty reply = %q, %v; want a nil error and an empty reply", out, err)
			}
			if _, err := c.gen(answer(t, 503, c.unavailable))(ctx, "p"); err == nil {
				t.Error("503 with a JSON body without an error field was taken for a reply")
			}
			_, err := c.gen(answer(t, 401, `{"error":"unauthorized"}`))(ctx, "p")
			if err == nil {
				t.Error("401 was taken for a reply")
			}
		})
	}
}

func TestOllamaLLMErrorNamesTheStatusAndBoundsTheBody(t *testing.T) {
	long := strings.Repeat("x", 5000)
	_, err := NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(answer(t, 503, long)).Generate(context.Background(), "p")
	if err == nil || !strings.Contains(err.Error(), "503") || len(err.Error()) > 300 {
		t.Fatalf("err = %v (%d bytes)", err, len(err.Error()))
	}
}

// kit's Ollama adapter quotes the server's error text with the status: the
// call's error names why the server refused it.
func TestOllamaLLMErrorQuotesTheServersText(t *testing.T) {
	for name, body := range map[string]string{
		"json": `{"error":"model 'm' requires more system memory"}`,
		"text": `model 'm' requires more system memory`,
	} {
		_, err := NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(answer(t, 500, body)).Generate(context.Background(), "p")
		if err == nil || !strings.Contains(err.Error(), "requires more system memory") {
			t.Errorf("%s: err = %v, want the server's text", name, err)
		}
	}
}

// hostedCases are the hosted clients with a normal 200 body.
func hostedCases() map[string]struct {
	gen func(c *http.Client) func(context.Context, string) (string, error)
	ok  string
} {
	return map[string]struct {
		gen func(c *http.Client) func(context.Context, string) (string, error)
		ok  string
	}{
		"openai": {func(c *http.Client) func(context.Context, string) (string, error) {
			return NewOpenAILLMProvider("k", "m").WithHTTPClient(c).Generate
		}, `{"choices":[{"message":{"content":"hello"}}]}`},
		"anthropic": {func(c *http.Client) func(context.Context, string) (string, error) {
			return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c).Generate
		}, `{"content":[{"type":"text","text":"hello"}]}`},
	}
}

// counting wraps c's transport and counts the requests that reach it.
func counting(c *http.Client, n *atomic.Int32) *http.Client {
	base := c.Transport
	return &http.Client{Transport: rtFn(func(r *http.Request) (*http.Response, error) {
		n.Add(1)
		return base.RoundTrip(r)
	})}
}

type rtFn func(*http.Request) (*http.Response, error)

func (f rtFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The SDKs retry a 5xx or 429 by default; a job counts its own attempts, so
// one failed call is one request.
func TestHostedLLMDoesNotRetry(t *testing.T) {
	for name, c := range hostedCases() {
		t.Run(name, func(t *testing.T) {
			for _, status := range []int{503, 429, 500} {
				var n atomic.Int32
				_, err := c.gen(counting(answer(t, status, `{}`), &n))(context.Background(), "p")
				if err == nil || n.Load() != 1 {
					t.Errorf("status %d: err %v after %d requests, want an error after one", status, err, n.Load())
				}
			}
		})
	}
}

// A transport error is not retried against the network either.
func TestHostedLLMTransportErrorIsOneAttempt(t *testing.T) {
	for name, c := range hostedCases() {
		t.Run(name, func(t *testing.T) {
			var n atomic.Int32
			down := &http.Client{Transport: rtFn(func(*http.Request) (*http.Response, error) {
				n.Add(1)
				return nil, errDown
			})}
			if _, err := c.gen(down)(context.Background(), "p"); err == nil || n.Load() != 1 {
				t.Errorf("err %v after %d requests, want an error after one", err, n.Load())
			}
		})
	}
}

var errDown = &net.OpError{Op: "dial", Err: errors.New("connection refused")}

// A hosted backend with no key refuses before any request.
func TestHostedLLMEmptyKeyRefuses(t *testing.T) {
	var n atomic.Int32
	c := counting(answer(t, 200, `{}`), &n)
	for name, p := range map[string]LLMProvider{
		"openai":    NewOpenAILLMProvider("", "m").WithHTTPClient(c),
		"anthropic": NewAnthropicLLMProvider("", "m").WithHTTPClient(c),
	} {
		_, err := p.Generate(context.Background(), "p")
		if err == nil || !strings.Contains(err.Error(), "API_KEY not set") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if n.Load() != 0 {
		t.Errorf("%d requests were sent without a key", n.Load())
	}
}

// Ollama with no model is the not-configured error, before any request.
func TestOllamaLLMNoModelIsNotConfigured(t *testing.T) {
	_, err := NewOllamaLLMProvider("http://ollama.invalid", "").Generate(context.Background(), "p")
	if !errors.Is(err, ErrModelNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

// The local backend reports the endpoint it calls; a hosted one has a fixed
// host and reports none, unless it was pointed at a compatible server.
func TestLLMEndpointAccessors(t *testing.T) {
	if got := EndpointOf(NewOllamaLLMProvider("http://10.0.0.5:11434", "m")); got != "http://10.0.0.5:11434" {
		t.Errorf("ollama endpoint = %q", got)
	}
	if got := EndpointOf(NewOllamaLLMProvider("", "m")); got != defaultOllamaEndpoint {
		t.Errorf("default ollama endpoint = %q", got)
	}
	if got := EndpointOf(NewOpenAILLMProvider("k", "m")); got != "" {
		t.Errorf("hosted openai endpoint = %q, want none", got)
	}
	if got := EndpointOf(NewAnthropicLLMProvider("k", "m")); got != "" {
		t.Errorf("hosted anthropic endpoint = %q, want none", got)
	}
	if got := EndpointOf(NewOpenAICompatibleLLMProvider("http://127.0.0.1:8080/v1", "m")); got != "http://127.0.0.1:8080/v1" {
		t.Errorf("compatible endpoint = %q", got)
	}
}

// An OpenAI-compatible server is called at its base URL, with no key, and
// names itself openai-compatible.
func TestOpenAICompatibleBaseURL(t *testing.T) {
	var path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"local"}}]}`))
	}))
	t.Cleanup(srv.Close)
	p := NewOpenAICompatibleLLMProvider(srv.URL+"/v1", "mlx-model")
	if p.Name() != backendOpenAICompatible {
		t.Errorf("name = %q", p.Name())
	}
	out, err := p.Generate(context.Background(), "p")
	if err != nil || out != "local" {
		t.Fatalf("out %q, err %v", out, err)
	}
	if path != "/v1/chat/completions" || auth != "" {
		t.Errorf("path %q, authorization %q", path, auth)
	}
}

// A completed call reports its usage to the context's recorder, and a failed
// one does not.
func TestLLMCallReportsUsage(t *testing.T) {
	ctx, rec := WithCallRecorder(context.Background())
	ok := NewOpenAILLMProvider("k", "gpt-x").WithHTTPClient(answer(t, 200,
		`{"choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`))
	if _, err := ok.Generate(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	bad := NewOpenAILLMProvider("k", "gpt-x").WithHTTPClient(answer(t, 500, `{}`))
	if _, err := bad.Generate(ctx, "p"); err == nil {
		t.Fatal("500 must fail")
	}
	got := rec.Usage()
	if len(got) != 1 || got[0].Scheme != "openai" || got[0].Model != "gpt-x" ||
		got[0].Usage.PromptTokens != 11 || got[0].Usage.CompletionTokens != 7 {
		t.Fatalf("usage = %+v", got)
	}
	ollama := NewOllamaLLMProvider("http://127.0.0.1:11434", "m").WithHTTPClient(answer(t, 200,
		`{"message":{"content":"hi"},"done":true,"prompt_eval_count":5,"eval_count":3}`))
	if _, err := ollama.Generate(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	u := rec.Usage()[1]
	if u.Scheme != "ollama" || u.Usage.TotalTokens != 8 {
		t.Fatalf("ollama usage = %+v", u)
	}
	if cost, known := u.Cost(ctx); !known || cost != 0 {
		t.Errorf("local cost = %v, %v; want free", cost, known)
	}
	if _, err := NewOpenAILLMProvider("k", "m").WithHTTPClient(answer(t, 200, `{"choices":[{"message":{"content":"x"}}]}`)).Generate(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
}

// A call carries a deadline: a hung backend fails the call.
func TestLLMCallHasDeadline(t *testing.T) {
	var deadline bool
	c := &http.Client{Transport: rtFn(func(r *http.Request) (*http.Response, error) {
		_, deadline = r.Context().Deadline()
		return nil, errDown
	})}
	_, _ = NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c).Generate(context.Background(), "p")
	if !deadline {
		t.Error("request context has no deadline")
	}
}

// A 2xx answer that carries no reply at all (OpenAI's choices or
// Anthropic's content missing or empty) or that carries an error object is
// a failed call, never an empty reply. A well-formed empty text stays a
// reply (TestLLMClientsAnswerStatus); Ollama's 2xx error field fails too.
func TestLLMReplyWithoutChoicesOrWithErrorFails(t *testing.T) {
	openai := func(c *http.Client) LLMProvider { return NewOpenAILLMProvider("k", "m").WithHTTPClient(c) }
	compat := func(c *http.Client) LLMProvider {
		return NewOpenAICompatibleLLMProvider("http://127.0.0.1:8080/v1", "m").WithHTTPClient(c)
	}
	anthropic := func(c *http.Client) LLMProvider { return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c) }
	ollama := func(c *http.Client) LLMProvider {
		return NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c)
	}
	for _, tc := range []struct {
		name string
		p    func(*http.Client) LLMProvider
		body string
		want string
	}{
		{"openai no choices", openai, `{"choices":[]}`, "no choices"},
		{"openai choices missing", openai, `{"id":"x"}`, "no choices"},
		{"openai error object", openai, `{"error":{"message":"overloaded","type":"server_error"}}`, "overloaded"},
		{"openai error beside choices", openai, `{"choices":[{"message":{"content":"x"}}],"error":{"message":"bad"}}`, "bad"},
		{"compatible no choices", compat, `{"choices":[]}`, "no choices"},
		{"compatible error object", compat, `{"error":{"message":"model not loaded"}}`, "model not loaded"},
		{"anthropic no content", anthropic, `{"content":[]}`, "no content"},
		{"anthropic content missing", anthropic, `{"id":"x","type":"message"}`, "no content"},
		{"anthropic error object", anthropic, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, "Overloaded"},
		{"ollama error field", ollama, `{"error":"model not found"}`, "model not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.p(answer(t, 200, tc.body)).Generate(context.Background(), "p")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Generate = %q, %v; want an error naming %q", out, err, tc.want)
			}
		})
	}
}

// A redirect is not followed: the 3xx fails the call, and the key never
// moves to the host the server names.
func TestLLMDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		followed.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"moved"}}],"content":[{"type":"text","text":"moved"}],"message":{"content":"moved"},"done":true}`))
	}))
	t.Cleanup(target.Close)
	redirecting := func(t *testing.T) *http.Client {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
		}))
		t.Cleanup(srv.Close)
		return &http.Client{Transport: rewrite{to: srv.URL}}
	}
	for name, mk := range map[string]func(*http.Client) LLMProvider{
		"openai":    func(c *http.Client) LLMProvider { return NewOpenAILLMProvider("k", "m").WithHTTPClient(c) },
		"anthropic": func(c *http.Client) LLMProvider { return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c) },
		"ollama": func(c *http.Client) LLMProvider {
			return NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c)
		},
	} {
		if out, err := mk(redirecting(t)).Generate(context.Background(), "p"); err == nil {
			t.Errorf("%s: 307 answered %q, want an error", name, out)
		}
	}
	if followed.Load() != 0 {
		t.Errorf("%d redirects followed", followed.Load())
	}
}
