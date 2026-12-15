package steps

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// URLFetcher fetches the raw content of a URL.
type URLFetcher struct {
	pipeline.BaseContract
	bridge *ClientBridge
	// maxBytes caps the body read (fetch.max_response_bytes).
	maxBytes int64
}

// URLFetcherOption configures a URLFetcher.
type URLFetcherOption func(*URLFetcher)

// WithURLHTTPClient sets a custom HTTP client for the fetcher.
//
// Deprecated: prefer WithURLClientBridge for full bridge configuration.
// Kept for backward compatibility.
func WithURLHTTPClient(c *http.Client) URLFetcherOption {
	return func(f *URLFetcher) {
		f.bridge = NewClientBridge(WithBridgeHTTPClient(c))
	}
}

// WithURLFetchGuard makes the fetcher dial through g, the guard built
// from the fetch.* config, and read bodies under its cap. Without it the
// default guard applies.
func WithURLFetchGuard(g *safefetch.Guard) URLFetcherOption {
	return func(f *URLFetcher) {
		f.bridge = NewClientBridge(WithBridgeFetchGuard(g))
		f.maxBytes = g.MaxResponseBytes()
	}
}

// WithURLMaxBytes caps the body the fetcher reads; n <= 0 keeps the
// current cap.
func WithURLMaxBytes(n int64) URLFetcherOption {
	return func(f *URLFetcher) {
		if n > 0 {
			f.maxBytes = n
		}
	}
}

// WithURLClientBridge replaces the ClientBridge used by the fetcher.
func WithURLClientBridge(b *ClientBridge) URLFetcherOption {
	return func(f *URLFetcher) { f.bridge = b }
}

// NewURLFetcher creates a URLFetcher with optional configuration.
func NewURLFetcher(opts ...URLFetcherOption) *URLFetcher {
	f := &URLFetcher{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{"Source"},
			Produces:  []string{"RawContent", "Metadata"},
			Resources: []string{pipeline.ResourceNetwork},
		}),
		bridge:   NewClientBridge(),
		maxBytes: safefetch.DefaultMaxResponseBytes,
	}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

func (s *URLFetcher) Name() string { return "url_fetcher" }

// isHTTPURL returns true only for http/https URLs.
func isHTTPURL(s string) bool {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (s *URLFetcher) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	rawURL := ""
	// Only use Source if it is a valid http/https URL; non-URL origin strings
	// such as "cli", "argument", "stdin", "clipboard", "import:pinboard" must
	// not be passed to the HTTP client.
	if isHTTPURL(draft.Source) {
		rawURL = strings.TrimSpace(draft.Source)
	}
	if rawURL == "" {
		// Fallback to RawContent if Source is missing/non-URL but content looks like a URL.
		if strings.HasPrefix(strings.TrimSpace(draft.RawContent), "http") {
			rawURL = strings.TrimSpace(draft.RawContent)
		}
	}
	if rawURL == "" {
		log.Printf("url_fetcher: no URL to fetch (Source: %q, RawContent length: %d)", safefetch.LogURL(ctx, draft.Source), len(draft.RawContent))
		return nil, fmt.Errorf("url_fetcher: no URL to fetch")
	}

	// shown is the URL as logged and reported: the host only under
	// safefetch.WithHostOnlyLogs (a capture preview).
	shown := safefetch.LogURL(ctx, rawURL)
	log.Printf("url_fetcher: fetching %s", shown)

	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("url_fetcher: build request: %w", err)
	}

	resp, err := s.bridge.Do(req)
	if err != nil {
		err = safefetch.RedactURLError(ctx, err)
		log.Printf("url_fetcher: fetch error: %v", err)
		wrapped := error(&pipeline.FetchError{Host: pipeline.FetchHost(rawURL), Err: fmt.Errorf("url_fetcher: fetch %s: %w", shown, err)})
		if isPermanentNetError(err) {
			return nil, pipeline.Permanent(wrapped)
		}
		return nil, wrapped
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("url_fetcher: unexpected status %d", resp.StatusCode)
		err := error(&pipeline.FetchError{
			Host: pipeline.FetchHost(rawURL), Status: resp.StatusCode,
			RateLimited: resp.StatusCode == http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "",
			Err:         fmt.Errorf("url_fetcher: unexpected status %d for %s", resp.StatusCode, shown),
		})
		if resp.StatusCode >= 400 && resp.StatusCode < 500 &&
			resp.StatusCode != http.StatusRequestTimeout &&
			resp.StatusCode != http.StatusTooManyRequests {
			// Worker detects PermanentError to skip retries (see worker.go process()).
			return nil, pipeline.Permanent(err)
		}
		return nil, err
	}

	// Over the cap is the page itself, not the host: permanent, and no
	// FetchError (the host answered). A declared length fails before
	// reading; otherwise the read stops one byte past the cap.
	if resp.ContentLength > s.maxBytes {
		return nil, pipeline.Permanent(fmt.Errorf("url_fetcher: fetch %s: %w", shown, &safefetch.TooLargeError{Limit: s.maxBytes}))
	}
	body, err := safefetch.ReadLimited(resp.Body, s.maxBytes)
	if errors.Is(err, safefetch.ErrTooLarge) {
		return nil, pipeline.Permanent(fmt.Errorf("url_fetcher: fetch %s: %w", shown, err))
	}
	if err != nil {
		// The connection broke mid-answer: no answer, as far as the host goes.
		return nil, &pipeline.FetchError{Host: pipeline.FetchHost(rawURL), Err: fmt.Errorf("url_fetcher: read body: %w", safefetch.RedactURLError(ctx, err))}
	}

	log.Printf("url_fetcher: fetched %d bytes", len(body))

	draft.RawContent = string(body)
	draft.Metadata["final_url"] = resp.Request.URL.String()
	// Where the fetch was addressed worked: a reanalysis that succeeds
	// reports it, so a failure on the same host can be told from a network
	// that reaches nothing.
	providers.ReportFetched(ctx, pipeline.FetchHost(rawURL))
	draft.Metadata["content_type"] = resp.Header.Get("Content-Type")
	stampAuthors(draft, rawURL, resp.Header.Get("Content-Type"), body)

	return draft, nil
}

// permanentPatterns lists substrings that indicate a non-retryable network error.
var permanentPatterns = []string{
	"no such host",
	"tls:",
	"certificate",
	"x509",
}

// isPermanentNetError returns true if the error message (via string matching)
// contains a known non-retryable network failure such as DNS resolution or TLS errors,
// or if the fetch guard refused the destination.
func isPermanentNetError(err error) bool {
	if safefetch.IsBlocked(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, pat := range permanentPatterns {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}
