package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// hangingOllama accepts a request and never answers it.
func hangingOllama(t *testing.T) *OllamaEmbeddingProvider {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(func() { close(done); srv.Close() })
	return NewOllamaEmbeddingProvider(srv.URL, "stub")
}

// A call that hangs fails by itself, as the provider's failure: a caller
// that takes a context error for its own cancellation must not see one.
func TestEmbed_HungCallFails(t *testing.T) {
	prev := embedTimeout
	embedTimeout = 50 * time.Millisecond
	t.Cleanup(func() { embedTimeout = prev })
	p := hangingOllama(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Embed(ctx, p, "x")
	if err == nil || !strings.Contains(err.Error(), "no answer within 50ms") {
		t.Fatalf("err = %v, want no answer within 50ms", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		t.Fatalf("err = %v, caller's context %v", err, ctx.Err())
	}
}

// A caller that gives up first gets its own cancellation.
func TestEmbed_CallerCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := Embed(ctx, hangingOllama(t), "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline", err)
	}
}
