package steps

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func limitGuard(max int64) *safefetch.Guard {
	return safefetch.New(safefetch.Options{
		Policy:           safefetch.Policy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		MaxResponseBytes: max,
	})
}

// A body over the guard's cap fails the fetch with ErrTooLarge, for good:
// a retry would fetch the same body.
func TestURLFetcher_BodyOverCap(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"content-length": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
		},
		// No Content-Length: the cap holds while the body streams.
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
			step := NewURLFetcher(WithURLFetchGuard(limitGuard(1024)))
			_, err := step.Run(context.Background(), &storage.KnowledgeObject{Source: srv.URL})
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

func TestURLFetcher_BodyAtCap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 1024)))
	}))
	defer srv.Close()
	got, err := NewURLFetcher(WithURLFetchGuard(limitGuard(1024))).Run(context.Background(), &storage.KnowledgeObject{Source: srv.URL})
	if err != nil || len(got.RawContent) != 1024 {
		t.Fatalf("got %v, want the 1024-byte body", err)
	}
}

// An injected client still gets a cap: the default one, or WithURLMaxBytes.
func TestURLFetcher_CapWithInjectedClient(t *testing.T) {
	var served atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n, _ := w.Write([]byte(strings.Repeat("x", 100)))
		served.Add(int64(n))
	}))
	defer srv.Close()
	step := NewURLFetcher(WithURLHTTPClient(srv.Client()), WithURLMaxBytes(99))
	if _, err := step.Run(context.Background(), &storage.KnowledgeObject{Source: srv.URL}); !errors.Is(err, safefetch.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if NewURLFetcher(WithURLHTTPClient(srv.Client())).maxBytes != safefetch.DefaultMaxResponseBytes {
		t.Error("injected client without a cap: want the default cap")
	}
}
