package steps

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// FeedFetcher fetches the raw content of an RSS/Atom/JSON Feed from a URL.
type FeedFetcher struct {
	pipeline.BaseContract
	bridge *ClientBridge
}

// FeedFetcherOption configures a FeedFetcher.
type FeedFetcherOption func(*FeedFetcher)

// WithHTTPClient sets a custom HTTP client for the fetcher.
//
// Deprecated: prefer WithFeedClientBridge for full bridge configuration.
// Kept for backward compatibility.
func WithHTTPClient(c *http.Client) FeedFetcherOption {
	return func(f *FeedFetcher) {
		f.bridge = NewClientBridge(WithBridgeHTTPClient(c))
	}
}

// WithFeedFetchGuard makes the fetcher dial through g, the guard built
// from the fetch.* config. Without it the default guard applies.
func WithFeedFetchGuard(g *safefetch.Guard) FeedFetcherOption {
	return func(f *FeedFetcher) {
		f.bridge = NewClientBridge(WithBridgeFetchGuard(g))
	}
}

// WithFeedClientBridge replaces the ClientBridge used by the fetcher.
func WithFeedClientBridge(b *ClientBridge) FeedFetcherOption {
	return func(f *FeedFetcher) { f.bridge = b }
}

// NewFeedFetcher creates a FeedFetcher with optional configuration.
func NewFeedFetcher(opts ...FeedFetcherOption) *FeedFetcher {
	f := &FeedFetcher{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{"Source"},
			Produces:  []string{"RawContent", "Metadata"},
			Resources: []string{pipeline.ResourceNetwork},
		}),
		bridge: NewClientBridge(),
	}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

func (s *FeedFetcher) Name() string { return "feed_fetcher" }

func (s *FeedFetcher) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	rawURL := resolveFeedURL(draft.Source, draft.RawContent, draft.Metadata)
	if rawURL == "" {
		return nil, fmt.Errorf("feed_fetcher: no source URL")
	}

	draft.Metadata["feed_url"] = rawURL

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("feed_fetcher: build request: %w", err)
	}
	applyConditionalFeedHeaders(req, draft.Metadata)

	resp, err := s.bridge.Do(req)
	if err != nil {
		wrapped := fmt.Errorf("feed_fetcher: fetch %s: %w", rawURL, err)
		if safefetch.IsBlocked(err) {
			return nil, pipeline.Permanent(wrapped)
		}
		return nil, wrapped
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		draft.Metadata["not_modified"] = true
		return draft, nil
	case http.StatusNotFound, http.StatusGone:
		draft.Metadata["feed_gone"] = true
		return draft, nil
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("feed_fetcher: unexpected status %d for %s", resp.StatusCode, rawURL)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("feed_fetcher: read body: %w", err)
	}

	draft.RawContent = string(body)

	if etag := resp.Header.Get("ETag"); etag != "" {
		draft.Metadata["etag"] = etag
	}
	if lm := resp.Header.Get("Last-Modified"); lm != "" {
		draft.Metadata["last_modified"] = lm
	}

	return draft, nil
}

func resolveFeedURL(source, rawContent string, metadata map[string]any) string {
	rawURL := strings.TrimSpace(source)
	if !isHTTPURL(rawURL) && isHTTPURL(rawContent) {
		if fid, ok := strings.CutPrefix(rawURL, "feed:"); ok && fid != "" {
			if cur, _ := metadata["feed_id"].(string); cur == "" {
				metadata["feed_id"] = fid
			}
		}
		rawURL = strings.TrimSpace(rawContent)
	}
	return rawURL
}

func applyConditionalFeedHeaders(req *http.Request, metadata map[string]any) {
	if etag, ok := metadata["etag"].(string); ok && etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lm, ok := metadata["last_modified"].(string); ok && lm != "" {
		req.Header.Set("If-Modified-Since", lm)
	}
}
