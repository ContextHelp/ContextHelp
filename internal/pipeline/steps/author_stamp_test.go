package steps

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/httpcassette"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A real captured YouTube page: the fetcher stamps the video's channel
// into the draft metadata where lateral discovery picks it up.
func TestURLFetcher_StampsAuthorsOfFetchedPage(t *testing.T) {
	const pageURL = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	f := NewURLFetcher(WithURLHTTPClient(httpcassette.Client(t, "../../pagemeta/authors/testdata/cassettes/youtube_watch")))
	draft := &storage.KnowledgeObject{Source: pageURL, Metadata: map[string]any{}}
	got, err := f.Run(context.Background(), draft)
	if err != nil {
		t.Fatal(err)
	}
	as, _ := got.Metadata[storage.MetadataAuthors].([]map[string]any)
	if len(as) == 0 || as[0]["handle"] != "RickAstleyYT" || as[0]["platform"] != "youtube" {
		t.Fatalf("authors metadata %#v", got.Metadata[storage.MetadataAuthors])
	}
}

func TestStampAuthors_NonHTMLAndAuthorlessPagesStampNothing(t *testing.T) {
	d := &storage.KnowledgeObject{Metadata: map[string]any{}}
	stampAuthors(d, "https://example.com/a.json", "application/json", []byte(`{"author":"x"}`))
	stampAuthors(d, "https://example.com/", "text/html", []byte("<html><body>hi</body></html>"))
	if _, ok := d.Metadata[storage.MetadataAuthors]; ok {
		t.Fatalf("stamped %#v", d.Metadata)
	}
}
