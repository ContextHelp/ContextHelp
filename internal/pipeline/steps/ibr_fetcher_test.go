package steps

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestIBRFetcher_Name(t *testing.T) {
	f := NewIBRFetcher(nil)
	assert.Equal(t, "ibr_fetcher", f.Name())
}

func TestIBRFetcher_Contract(t *testing.T) {
	f := NewIBRFetcher(nil)
	c := f.Contract()
	assert.Contains(t, c.Requires, "Source")
	assert.Contains(t, c.Produces, "RawContent")
	assert.Contains(t, c.Produces, "Metadata")
	assert.Contains(t, c.Capabilities, "browser")
}

func TestIBRFetcher_Run_FetchesViaIBRDaemon(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		args := body["args"].([]any)
		prompt := args[0].(string)
		assert.Contains(t, prompt, "https://example.com")

		json.NewEncoder(w).Encode(map[string]any{
			"extracts": []map[string]any{
				{"text": "<h1>Hello World</h1><p>Content here</p>"},
			},
			"tokenUsage": map[string]int{"prompt": 100, "completion": 50, "total": 150},
		})
	}))
	defer srv.Close()

	client := browser.NewClient(srv.URL, "test")
	guard := safefetch.New(safefetch.Options{Resolver: staticResolver{
		"example.com": {netip.MustParseAddr("93.184.216.34")},
	}})
	f := NewIBRFetcher(client, WithIBRFetchGuard(guard))

	draft := &storage.KnowledgeObject{
		Source: "https://example.com",
	}

	result, err := f.Run(context.Background(), draft)
	require.NoError(t, err)
	assert.Contains(t, result.RawContent, "Hello World")
	assert.Equal(t, "text/plain", result.ContentType) // "text" key → text/plain
	assert.Equal(t, "https://example.com", result.Metadata["source_url"])
}

func TestIBRFetcher_Run_NilClient_ReturnsError(t *testing.T) {
	f := NewIBRFetcher(nil)
	draft := &storage.KnowledgeObject{Source: "https://example.com"}
	_, err := f.Run(context.Background(), draft)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "browser not available")
}

func TestIBRFetcher_Run_NoURL_ReturnsError(t *testing.T) {
	client := browser.NewClient("http://localhost:1", "tok")
	f := NewIBRFetcher(client)
	draft := &storage.KnowledgeObject{}
	_, err := f.Run(context.Background(), draft)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no URL")
}

// daemonWithHead serves one daemon answer: the extraction and, when
// head is set, the real recorded page head (ibr's `head` field).
func daemonWithHead(t *testing.T, head json.RawMessage, sawHeadRequest *bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		*sawHeadRequest = body["head"] == true
		out := map[string]any{"extracts": []map[string]any{{"text": "<p>no author markup here</p>"}}}
		if head != nil {
			out["head"] = head
		}
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runIBR(t *testing.T, srv *httptest.Server, pageURL string, host string, ip string) *storage.KnowledgeObject {
	t.Helper()
	guard := safefetch.New(safefetch.Options{Resolver: staticResolver{host: {netip.MustParseAddr(ip)}}})
	f := NewIBRFetcher(browser.NewClient(srv.URL, "t"), WithIBRFetchGuard(guard))
	got, err := f.Run(context.Background(), &storage.KnowledgeObject{Source: pageURL})
	require.NoError(t, err)
	return got
}

func TestIBRFetcher_Run_KeepsRawHeadAndExtractsAuthorsFromIt(t *testing.T) {
	head, err := os.ReadFile("../../browser/testdata/head/arxiv_abs.json")
	require.NoError(t, err)
	var saw bool
	got := runIBR(t, daemonWithHead(t, head, &saw), "https://arxiv.org/abs/1706.03762", "arxiv.org", "151.101.67.42")
	assert.True(t, saw, "ibr_fetcher must ask the daemon for the page head")
	assert.NotNil(t, got.Metadata["ibr_head"], "the raw head is kept next to the extraction")
	as, _ := got.Metadata[storage.MetadataAuthors].([]map[string]any)
	require.Len(t, as, 5)
	assert.Equal(t, "Ashish Vaswani", as[0]["name"])
	assert.Equal(t, "arxiv", as[0]["platform"])
}

// An older ibr answers without a head: the fetch succeeds, with no head.
func TestIBRFetcher_Run_DaemonWithoutHeadStillFetches(t *testing.T) {
	var saw bool
	got := runIBR(t, daemonWithHead(t, nil, &saw), "https://example.com/a", "example.com", "93.184.216.34")
	assert.Contains(t, got.RawContent, "no author markup")
	assert.Nil(t, got.Metadata["ibr_head"])
	assert.Nil(t, got.Metadata[storage.MetadataAuthors])
}

// A head the daemon could not read ({"error": ...}) is not kept.
func TestIBRFetcher_Run_HeadErrorIsIgnored(t *testing.T) {
	var saw bool
	got := runIBR(t, daemonWithHead(t, json.RawMessage(`{"error":"navigation failed"}`), &saw), "https://example.com/a", "example.com", "93.184.216.34")
	assert.Nil(t, got.Metadata["ibr_head"])
	assert.Nil(t, got.Metadata[storage.MetadataAuthors])
}

// Only author-relevant head metadata is kept: a page's session and
// request tokens (a logged-in head carries them) never reach the object.
func TestIBRFetcher_Run_KeepsOnlyAuthorRelevantHead(t *testing.T) {
	head := json.RawMessage(`{"url":"https://github.com/golang/go","title":"golang/go","meta":[
	 {"name":"visitor-hmac","content":"SECRET-HMAC"},{"name":"visitor-payload","content":"SECRET-PAYLOAD"},
	 {"name":"fetch-nonce","content":"SECRET-NONCE"},{"name":"html-safe-nonce","content":"SECRET-SAFE"},
	 {"name":"request-id","content":"SECRET-REQ"},{"name":"user-login","content":"viewer-login"},
	 {"name":"octolytics-dimension-user_id","content":"4242"},{"name":"octolytics-dimension-repository_id","content":"23096959"},
	 {"name":"octolytics-dimension-user_login","content":"golang"},
	 {"property":"og:title","content":"golang/go"},{"name":"twitter:creator","content":"@golang"},
	 {"name":"author","content":"The Go Authors"},{"property":"article:author","content":"https://example.com/a"},
	 {"name":"citation_author","content":"Doe, Jane"},{"property":"profile:username","content":"golang"}],
	 "link":[{"rel":"canonical","href":"https://github.com/golang/go"},{"rel":"author","href":"https://github.com/golang"},{"rel":"stylesheet","href":"https://x/s.css"},{"rel":"csrf-token","href":"SECRET-LINK"}],
	 "jsonld":[{"text":"{\"@type\":\"Thing\"}"}]}`)
	var saw bool
	got := runIBR(t, daemonWithHead(t, head, &saw), "https://github.com/golang/go", "github.com", "140.82.112.3")
	kept, err := json.Marshal(got.Metadata["ibr_head"])
	require.NoError(t, err)
	for _, secret := range []string{"SECRET", "viewer-login", "4242", "23096959", "visitor", "nonce", "request-id", "stylesheet"} {
		assert.NotContains(t, string(kept), secret)
	}
	for _, want := range []string{"octolytics-dimension-user_login", "og:title", "twitter:creator", `"author"`, "article:author", "citation_author", "profile:username", "canonical", "Thing"} {
		assert.Contains(t, string(kept), want)
	}
}

// rel is a token list: author and canonical are kept when they are one of
// several tokens, in any case.
func TestIBRFetcher_Run_AllowlistMatchesRelByToken(t *testing.T) {
	head := json.RawMessage(`{"url":"https://example.com/a","title":"t","link":[
	 {"rel":"author noopener","href":"https://example.com/people/ada"},
	 {"rel":"Canonical","href":"https://example.com/a"},
	 {"rel":"stylesheet preload","href":"https://example.com/s.css"}]}`)
	var saw bool
	got := runIBR(t, daemonWithHead(t, head, &saw), "https://example.com/a", "example.com", "93.184.216.34")
	kept, err := json.Marshal(got.Metadata["ibr_head"])
	require.NoError(t, err)
	assert.Contains(t, string(kept), "people/ada")
	assert.Contains(t, string(kept), `"href":"https://example.com/a"`)
	assert.NotContains(t, string(kept), "s.css")
}
