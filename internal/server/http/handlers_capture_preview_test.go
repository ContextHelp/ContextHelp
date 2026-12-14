package http

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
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
		{"pipeline without fetch", map[string]any{"url": "https://example.com/a", "pipeline": "text.short"}, http.StatusUnprocessableEntity, "PIPELINE_NOT_PREVIEWABLE"},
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

// A pipeline that starts with a browser fetch hands the URL to another
// process, which may call a model: not previewable, and neither the
// browser daemon nor the page is contacted.
func TestCapturePreview_BrowserPipelineNotPreviewable(t *testing.T) {
	var browserHits, pageHits atomic.Int32
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		browserHits.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer daemon.Close()
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pageHits.Add(1)
		_, _ = w.Write([]byte("<html><body>secret</body></html>"))
	}))
	defer page.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard(), BrowserClient: browser.NewClient(daemon.URL, "")})

	for _, name := range []string{"url.authenticated", "url.interactive"} {
		code, data := postPreview(t, ts, map[string]any{"url": page.URL + "/inbox", "pipeline": name})
		if code != http.StatusUnprocessableEntity || errorCode(t, data) != "PIPELINE_NOT_PREVIEWABLE" {
			t.Errorf("%s: got %d %s, want 422 PIPELINE_NOT_PREVIEWABLE", name, code, data)
		}
	}
	if browserHits.Load() != 0 || pageHits.Load() != 0 {
		t.Errorf("browser contacted %d times, page %d times; want neither", browserHits.Load(), pageHits.Load())
	}
	assertNothingStored(t, ts)
}

// A feed previews through feed_fetcher and feed_parser only: the steps
// that deduplicate and enqueue items never run, so no job is stored.
func TestCapturePreview_FeedStopsBeforeEnqueue(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Field Notes</title>` +
			`<item><title>One</title><link>https://example.com/1</link></item>` +
			`<item><title>Two</title><link>https://example.com/2</link></item></channel></rss>`))
	}))
	defer feed.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard()})

	code, data := postPreview(t, ts, map[string]any{"url": feed.URL + "/rss", "pipeline": "feed.sync"})
	if code != http.StatusOK {
		t.Fatalf("status %d: %s", code, data)
	}
	var got previewResponse
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	steps, _ := got.Fetched["steps"].([]any)
	if got.Strategy != "feed_fetcher" || fmt.Sprint(steps) != "[feed_fetcher feed_parser]" {
		t.Errorf("strategy/steps = %q/%v, want feed_fetcher/[feed_fetcher feed_parser]", got.Strategy, steps)
	}
	assertNothingStored(t, ts)
}

// The feed and repository fetchers read under fetch.max_response_bytes
// too: 422 FETCH_TOO_LARGE.
func TestCapturePreview_FeedAndRepoTooLarge(t *testing.T) {
	big := func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"description":"` + strings.Repeat("x", 8192) + `"}`))
	}
	src := httptest.NewServer(http.HandlerFunc(big))
	defer src.Close()
	guard := safefetch.New(safefetch.Options{
		Policy:           safefetch.Policy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		MaxResponseBytes: 4096,
	})
	ts := newPreviewServer(t, builtins.BuildOpts{
		FetchGuard: guard,
		GitHub:     github.NewClient(github.WithBaseURL(src.URL), github.WithMaxResponseBytes(4096)),
	})
	for name, body := range map[string]map[string]any{
		"feed": {"url": src.URL + "/rss", "pipeline": "feed.sync"},
		"repo": {"url": "https://github.com/acme/widget"},
	} {
		code, data := postPreview(t, ts, body)
		if code != http.StatusUnprocessableEntity || errorCode(t, data) != "FETCH_TOO_LARGE" {
			t.Errorf("%s: got %d %s, want 422 FETCH_TOO_LARGE", name, code, data)
		}
	}
	assertNothingStored(t, ts)
}

// syncBuffer is a bytes.Buffer safe for the concurrent writes of the
// log and slog defaults.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs routes the log and slog defaults, at every level, into a
// buffer until the test ends.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	prevOut, prevFlags, prevSlog := log.Writer(), log.Flags(), slog.Default()
	log.SetOutput(buf)
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
		slog.SetDefault(prevSlog)
	})
	return buf
}

// A preview logs the host it fetched only, on success or failure, and
// names at most the host in an error answer: never the path, query or
// fragment of the URL. (A successful answer returns the source the
// caller posted.)
func TestCapturePreview_LogsHostOnly(t *testing.T) {
	const canary = "canary-7f3a"
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ok"):
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><head><title>T</title></head><body><p>one two</p></body></html>"))
		case strings.HasPrefix(r.URL.Path, "/odd"):
			w.Header().Set("Content-Type", "application/x-unknown")
			_, _ = w.Write([]byte("blob"))
		case strings.HasPrefix(r.URL.Path, "/redirect"):
			http.Redirect(w, r, "ftp://files.example/"+canary+"-target", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/huge"):
			_, _ = w.Write(bytes.Repeat([]byte("x"), 8192))
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer page.Close()
	guard := safefetch.New(safefetch.Options{
		Policy:           safefetch.Policy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		MaxResponseBytes: 4096,
	})
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: guard, GitHub: github.NewClient(github.WithBaseURL(page.URL))})
	logs := captureLogs(t)

	suffix := "/" + canary + "-path?token=" + canary + "-query#" + canary + "-fragment"
	cases := map[string]map[string]any{
		"fetched":    {"url": page.URL + "/ok" + suffix},
		"unknown":    {"url": page.URL + "/odd" + suffix},
		"not found":  {"url": page.URL + "/gone" + suffix},
		"redirect":   {"url": page.URL + "/redirect" + suffix},
		"too large":  {"url": page.URL + "/huge" + suffix},
		"feed":       {"url": page.URL + "/gone" + suffix, "pipeline": "feed.sync"},
		"repository": {"url": "https://github.com/" + canary + "-owner/" + canary + "-repo"},
	}
	for name, body := range cases {
		code, data := postPreview(t, ts, body)
		if code != http.StatusOK && strings.Contains(string(data), canary) {
			t.Errorf("%s: error answer (%d) carries the URL: %s", name, code, data)
		}
	}
	got := logs.String()
	if strings.Contains(got, canary) {
		t.Errorf("logs carry the URL:\n%s", got)
	}
	host := strings.TrimPrefix(page.URL, "http://")
	if !strings.Contains(got, host) {
		t.Errorf("logs do not name the host %s:\n%s", host, got)
	}
}

// requestIDField matches the request_id key and value of a text log line.
var requestIDField = regexp.MustCompile(`request_id=\S+`)

// A failed fetch is answered 502 FETCH_FAILED with a fixed message:
// the step's error (status, URL, transport detail) is not echoed. Its
// class is logged at debug only, and no log line carries the error
// text. The request id is random hex and can hold any digit run, so it
// is cut from the line before matching.
func TestCapturePreview_FetchFailureFixedMessage(t *testing.T) {
	const canary = "canary-5e1d"
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer gone.Close()
	ts := newPreviewServer(t, builtins.BuildOpts{FetchGuard: loopbackGuard()})
	logs := captureLogs(t)

	code, data := postPreview(t, ts, map[string]any{"url": gone.URL + "/" + canary})
	require.Equal(t, http.StatusBadGateway, code, "%s", data)
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(data, &env))
	assert.Equal(t, "FETCH_FAILED", env.Error.Code)
	assert.Equal(t, fetchFailedMessage, env.Error.Message)
	for _, leak := range []string{canary, strings.TrimPrefix(gone.URL, "http://"), "404"} {
		assert.NotContains(t, string(data), leak, "answer echoes the step error")
	}

	got := logs.String()
	assert.Contains(t, got, "level=DEBUG")
	assert.Contains(t, got, "class=sentinel:ErrFetchFailed")
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "class=sentinel:ErrFetchFailed") {
			assert.Contains(t, line, "level=DEBUG", "class logged above debug: %s", line)
			rest := requestIDField.ReplaceAllString(line, "")
			for _, leak := range []string{"err=", "status 404", "Not Found", canary, strings.TrimPrefix(gone.URL, "http://")} {
				assert.NotContains(t, rest, leak, "error text logged: %s", line)
			}
		}
	}
}
