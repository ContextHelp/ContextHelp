package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Each client reports why the model stopped; a reply cut at the token
// limit is Truncated. Ollama's is the server's done_reason; kit reports "stop"
// for a daemon too old to say.
func TestLLMReplyFinishReasonAndTruncation(t *testing.T) {
	cases := []struct {
		name      string
		reply     func(*http.Client) func(context.Context, string) (Reply, error)
		body      string
		finish    string
		truncated bool
	}{
		{"ollama length", ollamaReply, `{"message":{"content":"cut"},"done":true,"done_reason":"length"}`, "length", true},
		{"ollama stop", ollamaReply, `{"message":{"content":"whole"},"done":true,"done_reason":"stop"}`, "stop", false},
		{"ollama unsaid", ollamaReply, `{"message":{"content":"whole"},"done":true}`, "stop", false},
		{"openai length", func(c *http.Client) func(context.Context, string) (Reply, error) {
			return NewOpenAILLMProvider("k", "m").WithHTTPClient(c).Reply
		}, `{"choices":[{"message":{"content":"cut"},"finish_reason":"length"}]}`, "length", true},
		{"anthropic max_tokens", func(c *http.Client) func(context.Context, string) (Reply, error) {
			return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c).Reply
		}, `{"content":[{"type":"text","text":"cut"}],"stop_reason":"max_tokens"}`, "max_tokens", true},
		{"anthropic end_turn", func(c *http.Client) func(context.Context, string) (Reply, error) {
			return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c).Reply
		}, `{"content":[{"type":"text","text":"whole"}],"stop_reason":"end_turn"}`, "end_turn", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := c.reply(answer(t, 200, c.body))(context.Background(), "p")
			if err != nil {
				t.Fatal(err)
			}
			if r.FinishReason != c.finish || r.Truncated() != c.truncated || r.Text == "" {
				t.Errorf("reply = %+v, truncated %v; want finish %q truncated %v", r, r.Truncated(), c.finish, c.truncated)
			}
		})
	}
}

func ollamaReply(c *http.Client) func(context.Context, string) (Reply, error) {
	return NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c).Reply
}

// The factory's provider, recorder wrapper included, reports the whole
// reply through GenerateReply, a cut-off one with its unusable-reply
// error; a provider with none gives the text alone.
func TestGenerateReplyThroughFactoryWrapper(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"content":"cut"},"done":true,"done_reason":"length","prompt_eval_count":2,"eval_count":3}`))
	}))
	t.Cleanup(srv.Close)
	p := recordLLM(NewOllamaLLMProvider(srv.URL, "m"))
	ctx, rec := WithCallRecorder(context.Background())
	r, err := GenerateReply(ctx, p, "p")
	var unusable *UnusableReplyError
	if !errors.As(err, &unusable) || !r.Truncated() || r.Text != "cut" || r.Usage.TotalTokens != 5 {
		t.Fatalf("reply %+v, err %v", r, err)
	}
	if rec.Calls()["llm"] != 0 || len(rec.Usage()) != 1 {
		t.Errorf("calls = %v, usage %v; want no completed call, its tokens recorded", rec.Calls(), rec.Usage())
	}
	r, err = GenerateReply(context.Background(), NewStubLLMProvider(), "p")
	if err != nil || r.Text == "" || r.FinishReason != "" {
		t.Errorf("stub reply %+v, err %v", r, err)
	}
}

// A compatible server takes no key; with no model it is the
// not-configured error, before any request.
func TestOpenAICompatibleNeedsModelNotKey(t *testing.T) {
	_, err := NewOpenAICompatibleLLMProvider("http://127.0.0.1:1/v1", "").Generate(context.Background(), "p")
	if !errors.Is(err, ErrModelNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}

// A call to a compatible server on this machine or the private network is
// marked local (free); one to a remote host, or to OpenAI itself, is not.
func TestCompatibleLocalEndpoint(t *testing.T) {
	for url, want := range map[string]bool{
		"http://127.0.0.1:8080/v1":   true,
		"http://localhost:8080/v1":   true,
		"http://192.168.1.5:8080/v1": true,
		"https://llm.example.com/v1": false,
		"http://100.100.1.1:8080/v1": false,
	} {
		if got := NewOpenAICompatibleLLMProvider(url, "m").localEndpoint(); got != want {
			t.Errorf("%s: local = %v, want %v", url, got, want)
		}
	}
	if NewOpenAILLMProvider("k", "m").localEndpoint() {
		t.Error("hosted openai marked local")
	}
}
