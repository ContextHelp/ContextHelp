package steps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/github"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A feed over the guard's cap fails with ErrTooLarge, for good, whether
// its length is declared or it streams.
func TestFeedFetcher_BodyOverCap(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"content-length": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
		},
		"streamed": func(w http.ResponseWriter, _ *http.Request) {
			for range 64 {
				_, _ = w.Write([]byte(strings.Repeat("x", 512)))
				w.(http.Flusher).Flush()
			}
		},
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			_, err := NewFeedFetcher(WithFeedFetchGuard(limitGuard(1024))).Run(context.Background(), &storage.KnowledgeObject{Source: srv.URL})
			if !errors.Is(err, safefetch.ErrTooLarge) {
				t.Fatalf("err = %v, want ErrTooLarge", err)
			}
			var perm *pipeline.PermanentError
			if !errors.As(err, &perm) {
				t.Errorf("err = %v, want permanent", err)
			}
		})
	}
}

func TestFeedFetcher_BodyAtCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 1024)))
	}))
	defer srv.Close()
	got, err := NewFeedFetcher(WithFeedFetchGuard(limitGuard(1024))).Run(context.Background(), &storage.KnowledgeObject{Source: srv.URL})
	if err != nil || len(got.RawContent) != 1024 {
		t.Fatalf("got %v, want the 1024-byte body", err)
	}
}

// An injected client still reads under the default cap.
func TestFeedFetcher_DefaultCapWithInjectedClient(t *testing.T) {
	if NewFeedFetcher(WithHTTPClient(http.DefaultClient)).maxBytes != safefetch.DefaultMaxResponseBytes {
		t.Error("injected client: want the default cap")
	}
}

// An API answer over the client's cap fails the repository fetch with
// ErrTooLarge, for good, and is not a host failure (the API answered).
func TestGitHubRepoFetcher_BodyOverCap(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"description":"` + strings.Repeat("x", 4096) + `"}`))
	}))
	defer api.Close()
	client := github.NewClient(github.WithBaseURL(api.URL), github.WithMaxResponseBytes(1024))
	_, err := NewGitHubRepoFetcher(client).Run(context.Background(), &storage.KnowledgeObject{Source: "https://github.com/acme/widget"})
	if !errors.Is(err, safefetch.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	var perm *pipeline.PermanentError
	if !errors.As(err, &perm) {
		t.Errorf("err = %v, want permanent", err)
	}
	var fe *pipeline.FetchError
	if errors.As(err, &fe) {
		t.Errorf("err = %v, want no host failure", err)
	}
}
