package authorx_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx/authorxtest"
)

// The resolver reads the same real recorded pages; the cassette client
// stands in for the guarded network client.
func TestHTTPResolver_ResolvesFromFetchedPage(t *testing.T) {
	u := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	r := &authorx.HTTPResolver{Client: authorxtest.Client(t, "youtube_watch")}
	got, err := r.ResolveAuthors(context.Background(), u)
	if err != nil || len(got) == 0 || got[0].Handle != "RickAstleyYT" {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestHTTPResolver_NonSuccessStatusYieldsNoAuthor(t *testing.T) {
	r := &authorx.HTTPResolver{Client: &http.Client{Transport: statusRT(http.StatusForbidden)}}
	got, err := r.ResolveAuthors(context.Background(), "https://medium.com/@a/b-1")
	if err != nil || got != nil {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestHTTPResolver_NilClientIsNoop(t *testing.T) {
	got, err := (&authorx.HTTPResolver{}).ResolveAuthors(context.Background(), "https://example.com/")
	if err != nil || got != nil {
		t.Fatalf("got %+v err %v", got, err)
	}
}

type statusRT int

func (s statusRT) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: int(s), Header: http.Header{}, Body: http.NoBody}, nil
}

type headerRT struct{ got *http.Header }

func (h headerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	*h.got = r.Header.Clone()
	return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: http.NoBody}, nil
}

// The lookup identifies itself with a generic agent, not Go's default.
func TestHTTPResolver_SendsAGenericUserAgent(t *testing.T) {
	var got http.Header
	r := &authorx.HTTPResolver{Client: &http.Client{Transport: headerRT{&got}}}
	if _, err := r.ResolveAuthors(context.Background(), "https://example.com/p"); err != nil {
		t.Fatal(err)
	}
	if ua := got.Get("User-Agent"); ua == "" || strings.HasPrefix(ua, "Go-http-client") {
		t.Fatalf("User-Agent %q", ua)
	}
}
