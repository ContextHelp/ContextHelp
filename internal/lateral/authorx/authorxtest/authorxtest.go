// Package authorxtest hands strategy tests the authors of the real pages
// recorded under pagemeta/authors/testdata/cassettes, so a strategy is exercised
// on what the extractor really returns rather than on hand-built hints.
package authorxtest

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/httpcassette"
	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx"
)

// Authors replays the cassette name for pageURL and extracts its authors.
func Authors(t testing.TB, name, pageURL string) []lateral.Author {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "..", "..", "..", "pagemeta", "authors", "testdata", "cassettes", name)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, pageURL, http.NoBody)
	if err != nil {
		t.Fatalf("authorxtest: request %s: %v", pageURL, err)
	}
	resp, err := httpcassette.Client(t, dir).Do(req)
	if err != nil {
		t.Fatalf("authorxtest: get %s: %v", pageURL, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("authorxtest: read %s: %v", pageURL, err)
	}
	return authorx.Extract(pageURL, b)
}

// Resolver is an AuthorResolver replaying the same cassettes: the HTTP
// fallback path with the network swapped for a recording.
type Resolver struct {
	T    testing.TB
	Name string
}

// ResolveAuthors implements lateral.AuthorResolver.
func (r Resolver) ResolveAuthors(_ context.Context, pageURL string) ([]lateral.Author, error) {
	return Authors(r.T, r.Name, pageURL), nil
}

// Client replays the cassette name as an *http.Client, for code that
// fetches a page itself (a capture step) and is handed a client.
func Client(t testing.TB, name string) *http.Client {
	_, file, _, _ := runtime.Caller(0)
	return httpcassette.Client(t, filepath.Join(filepath.Dir(file), "..", "..", "..", "pagemeta", "authors", "testdata", "cassettes", name))
}

// Recorded extracts the authors of pageURL from the page excerpt recorded
// as pagemeta/authors/testdata/recordings/<name> (an author block of a post
// captured through ibr).
func Recorded(t testing.TB, pageURL, name string) []lateral.Author {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "pagemeta", "authors", "testdata", "recordings", name))
	if err != nil {
		t.Fatalf("authorxtest: %v", err)
	}
	return authorx.Extract(pageURL, b)
}
