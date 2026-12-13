package http

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/github"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// newPreviewServer is newTestServerBundle over a registry built with
// opts, so fetch steps reach local test servers instead of the network.
func newPreviewServer(t *testing.T, opts builtins.BuildOpts) *testServerBundle {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	pipes, err := builtins.ConfiguredRegistryWithOpts(opts)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), pipes, search.NewEngine(driver), "", nil)
	ts := &testServerBundle{Server: httptest.NewServer(NewRouter(svc, false, nil)), svc: svc}
	t.Cleanup(ts.Close)
	return ts
}

// loopbackGuard lets fetches reach 127.0.0.1, where test servers listen.
func loopbackGuard() *safefetch.Guard {
	return safefetch.New(safefetch.Options{Policy: safefetch.Policy{
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	}})
}

type previewResponse struct {
	Pipeline     string         `json:"pipeline"`
	Strategy     string         `json:"strategy"`
	Fetched      map[string]any `json:"fetched"`
	WordEstimate int            `json:"word_estimate"`
}

func postPreview(t *testing.T, ts *testServerBundle, body any) (int, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(ts.URL+"/api/v1/capture/preview", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.Bytes()
}

// storedCounts is how many objects and jobs the store holds.
func storedCounts(t *testing.T, ts *testServerBundle) (objects, jobCount int) {
	t.Helper()
	st := ts.svc.Store(ownerCtx())
	_, objects, err := st.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll})
	if err != nil {
		t.Fatal(err)
	}
	js, _, err := ts.svc.ListJobs(ownerCtx(), storage.JobFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return objects, len(js)
}

func assertNothingStored(t *testing.T, ts *testServerBundle) {
	t.Helper()
	if objects, jobCount := storedCounts(t, ts); objects != 0 || jobCount != 0 {
		t.Errorf("stored %d objects, %d jobs; a preview stores nothing", objects, jobCount)
	}
}

// A GitHub repository URL routes like a capture (the repository
// pipeline), runs its fetch and mapping without persisting, and reports
// the repository fields it would keep.
func TestCapturePreview_GitHubRepo(t *testing.T) {
	var apiHits atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiHits.Add(1)
		switch r.URL.Path {
		case "/repos/acme/widget":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name": "widget", "full_name": "acme/widget", "html_url": "https://github.com/acme/widget",
				"owner": map[string]any{"login": "acme"}, "description": "A small widget library",
				"language": "Go", "stargazers_count": 42, "default_branch": "main",
			})
		case "/repos/acme/widget/readme":
			_, _ = w.Write([]byte("# Widget\n\nWidgets for every occasion."))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{GitHub: github.NewClient(github.WithBaseURL(api.URL))})

	code, data := postPreview(t, ts, map[string]any{"url": "https://github.com/acme/widget"})
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, data)
	}
	var got previewResponse
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Pipeline != "url.github.repo" || got.Strategy != "github_repo_fetcher" {
		t.Errorf("pipeline/strategy = %q/%q, want url.github.repo/github_repo_fetcher", got.Pipeline, got.Strategy)
	}
	if got.Fetched["source"] != "https://github.com/acme/widget" || got.Fetched["type"] != "repo" || got.Fetched["subtype"] != "github" {
		t.Errorf("fetched = %v, want the repository source typed repo/github", got.Fetched)
	}
	meta, _ := got.Fetched["metadata"].(map[string]any)
	if meta["owner"] != "acme" || meta["name"] != "widget" || meta["stars"] != float64(42) || meta["language"] != "Go" {
		t.Errorf("fetched.metadata = %v, want the repository fields", meta)
	}
	if got.WordEstimate <= 0 {
		t.Errorf("word_estimate = %d, want > 0", got.WordEstimate)
	}
	if apiHits.Load() == 0 {
		t.Error("the repository API was never called")
	}
	assertNothingStored(t, ts)
}

// A URL no pattern claims routes to the server's default URL pipeline,
// fetched and cleaned without persisting.
func TestCapturePreview_UnknownHostUsesDefaultPipeline(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Field Notes</title></head>` +
			`<body><nav>Home About</nav><article><p>one two three four five</p></article></body></html>`))
	}))
	defer page.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard()})

	src := page.URL + "/notes"
	code, data := postPreview(t, ts, map[string]any{"url": src})
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, data)
	}
	var got previewResponse
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Pipeline != "url.generic" || got.Strategy != "url_fetcher" {
		t.Errorf("pipeline/strategy = %q/%q, want url.generic/url_fetcher", got.Pipeline, got.Strategy)
	}
	if got.Fetched["source"] != src || got.Fetched["title"] != "Field Notes" {
		t.Errorf("fetched = %v, want source %q titled Field Notes", got.Fetched, src)
	}
	if got.WordEstimate < 5 || got.WordEstimate > 10 {
		t.Errorf("word_estimate = %d, want the cleaned page's few words", got.WordEstimate)
	}
	assertNothingStored(t, ts)
}

// The preview takes a URL only: content, or any field but url and
// pipeline, is refused before anything is fetched.
func TestCapturePreview_RejectsContent(t *testing.T) {
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard()})
	for name, body := range map[string]map[string]any{
		"content":   {"url": "https://example.com/a", "content": "page text"},
		"selection": {"url": "https://example.com/a", "selection": "page text"},
	} {
		code, data := postPreview(t, ts, body)
		if code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", name, code, data)
		}
	}
	assertNothingStored(t, ts)
}

func TestCapturePreview_BadRequests(t *testing.T) {
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard()})
	cases := []struct {
		name     string
		body     map[string]any
		status   int
		wantCode string
	}{
		{"missing url", map[string]any{}, http.StatusBadRequest, "MISSING_URL"},
		{"file url", map[string]any{"url": "file:///etc/passwd"}, http.StatusBadRequest, "INVALID_URL"},
		{"no host", map[string]any{"url": "https:///path"}, http.StatusBadRequest, "INVALID_URL"},
		{"unknown pipeline", map[string]any{"url": "https://example.com/a", "pipeline": "no.such"}, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND"},
		{"pipeline without fetch", map[string]any{"url": "https://example.com/a", "pipeline": "text.short"}, http.StatusUnprocessableEntity, "PIPELINE_NOT_FETCHING"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, data := postPreview(t, ts, tc.body)
			if code != tc.status || errorCode(t, data) != tc.wantCode {
				t.Errorf("got %d %s, want %d %s", code, data, tc.status, tc.wantCode)
			}
		})
	}
	assertNothingStored(t, ts)
}

// The preview fetches through the same guard as a capture: by default a
// private-network address is refused and never contacted.
func TestCapturePreview_PrivateAddressRefused(t *testing.T) {
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte("internal admin page"))
	}))
	defer internal.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{})

	code, data := postPreview(t, ts, map[string]any{"url": internal.URL + "/admin"})
	if code != http.StatusUnprocessableEntity || errorCode(t, data) != "FETCH_BLOCKED" {
		t.Errorf("got %d %s, want 422 FETCH_BLOCKED", code, data)
	}
	if hits.Load() != 0 {
		t.Errorf("private address contacted %d times", hits.Load())
	}
	assertNothingStored(t, ts)
}

// A source that answers with an error is a failed fetch, not a preview.
func TestCapturePreview_FetchFailure(t *testing.T) {
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer gone.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard()})

	code, data := postPreview(t, ts, map[string]any{"url": gone.URL + "/missing"})
	if code != http.StatusBadGateway || errorCode(t, data) != "FETCH_FAILED" {
		t.Errorf("got %d %s, want 502 FETCH_FAILED", code, data)
	}
	assertNothingStored(t, ts)
}

// A page over fetch.max_response_bytes is refused while it streams, not
// read whole: 422 FETCH_TOO_LARGE.
func TestCapturePreview_FetchTooLarge(t *testing.T) {
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		for range 16 {
			_, _ = w.Write(bytes.Repeat([]byte("word "), 256))
			w.(http.Flusher).Flush()
		}
	}))
	defer big.Close()
	guard := safefetch.New(safefetch.Options{
		Policy:           safefetch.Policy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		MaxResponseBytes: 4096,
	})
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: guard})

	code, data := postPreview(t, ts, map[string]any{"url": big.URL + "/huge"})
	if code != http.StatusUnprocessableEntity || errorCode(t, data) != "FETCH_TOO_LARGE" {
		t.Errorf("got %d %s, want 422 FETCH_TOO_LARGE", code, data)
	}
	assertNothingStored(t, ts)
}
