package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// countingServer answers every request with body and counts the requests.
func countingServer(t *testing.T, body string) (*http.Client, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &http.Client{Transport: rewrite{to: srv.URL}}, &n
}

// A reply the model cut off at its output limit, whatever the backend
// calls it, is recorded as an unusable reply, not a completed call, and
// the run makes no further call; a reply that stopped normally is used.
func TestRecordedLLMTruncatedFinishReasonIsUnusable(t *testing.T) {
	cases := []struct {
		name      string
		llm       func(*http.Client) LLMProvider
		body      string
		truncated bool
	}{
		{"ollama length", func(c *http.Client) LLMProvider {
			return NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c)
		}, `{"message":{"content":"cut"},"done":true,"done_reason":"length"}`, true},
		{"ollama stop", func(c *http.Client) LLMProvider {
			return NewOllamaLLMProvider("http://ollama.invalid", "m").WithHTTPClient(c)
		}, `{"message":{"content":"whole"},"done":true,"done_reason":"stop"}`, false},
		{"openai length", func(c *http.Client) LLMProvider {
			return NewOpenAILLMProvider("k", "m").WithHTTPClient(c)
		}, `{"choices":[{"message":{"content":"cut"},"finish_reason":"length"}]}`, true},
		{"openai stop", func(c *http.Client) LLMProvider {
			return NewOpenAILLMProvider("k", "m").WithHTTPClient(c)
		}, `{"choices":[{"message":{"content":"whole"},"finish_reason":"stop"}]}`, false},
		{"anthropic max_tokens", func(c *http.Client) LLMProvider {
			return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c)
		}, `{"content":[{"type":"text","text":"cut"}],"stop_reason":"max_tokens"}`, true},
		{"anthropic end_turn", func(c *http.Client) LLMProvider {
			return NewAnthropicLLMProvider("k", "m").WithHTTPClient(c)
		}, `{"content":[{"type":"text","text":"whole"}],"stop_reason":"end_turn"}`, false},
	}
	for _, c := range cases {
		for _, via := range []string{"generate", "reply"} {
			t.Run(c.name+" "+via, func(t *testing.T) {
				client, hits := countingServer(t, c.body)
				llm := recordLLM(c.llm(client))
				ctx, rec := WithCallRecorder(context.Background())
				call := func() (string, error) {
					if via == "reply" {
						r, err := GenerateReply(ctx, llm, "p")
						return r.Text, err
					}
					return llm.Generate(ctx, "p")
				}
				out, err := call()
				var unusable *UnusableReplyError
				if !c.truncated {
					if err != nil || out != "whole" || rec.Err() != nil || rec.Calls()["llm"] != 1 {
						t.Fatalf("reply %q, err %v, recorder %v, calls %v", out, err, rec.Err(), rec.Calls())
					}
					if _, err := call(); err != nil || hits.Load() != 2 {
						t.Fatalf("second call: err %v, %d requests", err, hits.Load())
					}
					return
				}
				if !errors.As(err, &unusable) || unusable.Provider != "llm" {
					t.Fatalf("err = %v, want an UnusableReplyError of kind llm", err)
				}
				if via == "generate" && out != "" {
					t.Errorf("reply = %q, want none from a cut-off answer", out)
				}
				var callErr *CallError
				if errors.As(rec.Err(), &callErr) {
					t.Errorf("recorder holds a CallError: %v", rec.Err())
				}
				if !errors.As(rec.Err(), &unusable) {
					t.Errorf("recorder = %v, want the unusable reply", rec.Err())
				}
				if rec.Calls()["llm"] != 0 {
					t.Errorf("a cut-off reply counted as a completed call: %v", rec.Calls())
				}
				if _, err := call(); !errors.Is(err, ErrSkippedAfterUnusableReply) {
					t.Errorf("second call err = %v, want ErrSkippedAfterUnusableReply", err)
				}
				if hits.Load() != 1 {
					t.Errorf("%d requests, want the second call skipped", hits.Load())
				}
			})
		}
	}
}
