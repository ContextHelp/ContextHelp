package steps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// DefaultEnclosureMaxBytes is the default maximum byte size of one fetched
// podcast audio enclosure (500 MB, 524,288,000 bytes).
const DefaultEnclosureMaxBytes int64 = 524288000

// defaultEnclosureTimeout bounds an audio enclosure download.
const defaultEnclosureTimeout = 5 * time.Minute

// audioEnclosureExtensions maps recognized audio file extensions to MIME types.
var audioEnclosureExtensions = map[string]string{
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".mp4":  "audio/mp4",
	".wav":  "audio/wav",
	".ogg":  "audio/ogg",
	".opus": "audio/opus",
	".aac":  "audio/aac",
	".flac": "audio/flac",
	".webm": "audio/webm",
}

// audioMIMEToExt maps common audio MIME types to a file extension for scratch
// materialization when the URL path carries no recognized audio extension.
var audioMIMEToExt = map[string]string{
	"audio/mpeg":   ".mp3",
	"audio/mp3":    ".mp3",
	"audio/mp4":    ".m4a",
	"audio/x-m4a":  ".m4a",
	"audio/aac":    ".aac",
	"audio/wav":    ".wav",
	"audio/x-wav":  ".wav",
	"audio/wave":   ".wav",
	"audio/ogg":    ".ogg",
	"audio/opus":   ".opus",
	"audio/flac":   ".flac",
	"audio/x-flac": ".flac",
	"audio/webm":   ".webm",
}

// IsAudioEnclosure reports whether an enclosure URL and/or declared MIME type
// represent a supported podcast audio enclosure.
func IsAudioEnclosure(enclosureURL, enclosureType string) bool {
	if strings.TrimSpace(enclosureURL) == "" {
		return false
	}
	mt := normalizedMediaType(enclosureType)
	if strings.HasPrefix(mt, "audio/") {
		return true
	}
	if mt == "" || mt == mimeOctetStream || mt == "binary/octet-stream" {
		_, ok := audioExtFromURL(enclosureURL)
		return ok
	}
	return false
}

// EnclosureFetcher downloads a podcast episode audio enclosure through
// safefetch, enforces a byte cap without unbounded buffering, and stores the
// audio as a content-addressed original in storage.BlobStore for downstream
// transcription via pipeline.MediaPath.
type EnclosureFetcher struct {
	pipeline.BaseContract
	bridge   *ClientBridge
	maxBytes int64
	blobs    storage.BlobStore
}

// EnclosureFetcherOption configures an EnclosureFetcher.
type EnclosureFetcherOption func(*EnclosureFetcher)

// WithEnclosureFetchGuard makes the fetcher dial through g (built from fetch.*).
func WithEnclosureFetchGuard(g *safefetch.Guard) EnclosureFetcherOption {
	return func(f *EnclosureFetcher) {
		f.bridge = NewClientBridge(
			WithBridgeFetchGuard(g),
			WithBridgeTimeout(defaultEnclosureTimeout),
		)
	}
}

// WithEnclosureClientBridge replaces the ClientBridge used by the fetcher.
func WithEnclosureClientBridge(b *ClientBridge) EnclosureFetcherOption {
	return func(f *EnclosureFetcher) { f.bridge = b }
}

// WithEnclosureHTTPClient replaces the underlying HTTP client (for tests).
func WithEnclosureHTTPClient(c *http.Client) EnclosureFetcherOption {
	return func(f *EnclosureFetcher) {
		f.bridge = NewClientBridge(WithBridgeHTTPClient(c))
	}
}

// WithEnclosureMaxBytes sets the maximum allowed enclosure size in bytes.
// Non-positive values keep DefaultEnclosureMaxBytes.
func WithEnclosureMaxBytes(n int64) EnclosureFetcherOption {
	return func(f *EnclosureFetcher) {
		if n > 0 {
			f.maxBytes = n
		}
	}
}

// WithEnclosureBlobStore sets the BlobStore used to persist fetched audio.
// When nil, Run falls back to pipeline.BlobsFromContext(ctx).
func WithEnclosureBlobStore(store storage.BlobStore) EnclosureFetcherOption {
	return func(f *EnclosureFetcher) { f.blobs = store }
}

// NewEnclosureFetcher constructs an EnclosureFetcher with optional config.
func NewEnclosureFetcher(opts ...EnclosureFetcherOption) *EnclosureFetcher {
	f := &EnclosureFetcher{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{},
			Produces:  []string{"RawContent", "ContentType", "Metadata", "Graph"},
			Resources: []string{pipeline.ResourceNetwork},
			Version:   1,
		}),
		bridge:   NewClientBridge(WithBridgeTimeout(defaultEnclosureTimeout)),
		maxBytes: DefaultEnclosureMaxBytes,
	}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

func (s *EnclosureFetcher) Name() string { return "enclosure_fetcher" }

func (s *EnclosureFetcher) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	preserveEpisodeMetadata(draft.Metadata)

	rawURL := enclosureURLFromDraft(draft)
	if rawURL == "" {
		return nil, pipeline.Permanent(fmt.Errorf("enclosure_fetcher: no enclosure URL to fetch"))
	}

	maxBytes := s.maxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultEnclosureMaxBytes
	}

	fetched, err := s.fetchEnclosureStream(ctx, rawURL, maxBytes)
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.Remove(fetched.tmpPath) }()

	orig := blob.Original{
		Key:         fetched.digest,
		SHA256:      fetched.digest,
		ContentType: fetched.contentType,
		FileName:    enclosureFileName(fetched.finalURL, rawURL, fetched.ext),
		Size:        fetched.size,
	}
	if err := s.storeEnclosureBlob(ctx, draft, fetched.tmpPath, orig); err != nil {
		return nil, err
	}

	draft.ContentType = fetched.contentType
	draft.Metadata["enclosure_url"] = rawURL
	draft.Metadata["final_url"] = fetched.finalURL
	draft.Metadata["content_type"] = fetched.contentType
	draft.Metadata["enclosure_size_bytes"] = fetched.size
	providers.ReportFetched(ctx, pipeline.FetchHost(rawURL))

	return draft, nil
}

type fetchedEnclosure struct {
	tmpPath     string
	finalURL    string
	contentType string
	ext         string
	digest      string
	size        int64
}

func (s *EnclosureFetcher) fetchEnclosureStream(ctx context.Context, rawURL string, maxBytes int64) (fetchedEnclosure, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fetchedEnclosure{}, pipeline.Permanent(fmt.Errorf("enclosure_fetcher: build request: %w", err))
	}

	resp, err := s.bridge.Do(req)
	if err != nil {
		wrapped := error(&pipeline.FetchError{
			Host: pipeline.FetchHost(rawURL),
			Err:  fmt.Errorf("enclosure_fetcher: fetch %s: %w", rawURL, err),
		})
		if isPermanentNetError(err) {
			return fetchedEnclosure{}, pipeline.Permanent(wrapped)
		}
		return fetchedEnclosure{}, wrapped
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fetchedEnclosure{}, enclosureStatusError(rawURL, resp)
	}

	finalURL := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	contentType, ext, err := verifyAudioResponse(resp.Header.Get("Content-Type"), finalURL, rawURL)
	if err != nil {
		return fetchedEnclosure{}, pipeline.Permanent(err)
	}

	if resp.ContentLength > maxBytes {
		return fetchedEnclosure{}, pipeline.Permanent(fmt.Errorf(
			"enclosure_fetcher: enclosure size %d exceeds enclosure_max_bytes (%d) for %s",
			resp.ContentLength, maxBytes, rawURL,
		))
	}

	tmpPath, size, digest, err := downloadBoundedToTemp(ctx, resp.Body, maxBytes, rawURL)
	if err != nil {
		return fetchedEnclosure{}, err
	}
	return fetchedEnclosure{
		tmpPath:     tmpPath,
		finalURL:    finalURL,
		contentType: contentType,
		ext:         ext,
		digest:      digest,
		size:        size,
	}, nil
}

func enclosureStatusError(rawURL string, resp *http.Response) error {
	err := error(&pipeline.FetchError{
		Host:        pipeline.FetchHost(rawURL),
		Status:      resp.StatusCode,
		RateLimited: resp.StatusCode == http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "",
		Err:         fmt.Errorf("enclosure_fetcher: unexpected status %d for %s", resp.StatusCode, rawURL),
	})
	if resp.StatusCode >= 400 && resp.StatusCode < 500 &&
		resp.StatusCode != http.StatusRequestTimeout &&
		resp.StatusCode != http.StatusTooManyRequests {
		return pipeline.Permanent(err)
	}
	return err
}

func (s *EnclosureFetcher) storeEnclosureBlob(ctx context.Context, draft *storage.KnowledgeObject, tmpPath string, orig blob.Original) error {
	store := s.blobs
	if store == nil {
		store = pipeline.BlobsFromContext(ctx)
	}
	if store != nil {
		if err := putTempBlob(ctx, store, tmpPath, orig); err != nil {
			return fmt.Errorf("enclosure_fetcher: store blob: %w", err)
		}
		draft.RawContent = ""
	} else {
		// Stateless run with no blob store: keep bytes on draft so MediaPath can
		// verify the hash against orig.Key and materialize a scratch file.
		data, rerr := os.ReadFile(tmpPath) // #nosec G304 -- private temp file created by downloadBoundedToTemp
		if rerr != nil {
			return fmt.Errorf("enclosure_fetcher: read temp file: %w", rerr)
		}
		draft.RawContent = string(data)
	}

	if draft.ID != "" {
		if err := blob.AttachOriginal(draft, orig, ""); err != nil {
			return fmt.Errorf("enclosure_fetcher: attach original: %w", err)
		}
		return nil
	}
	draft.Metadata[blob.MetaOriginalBlobKey] = orig.Key
	return nil
}

// enclosureURLFromDraft resolves the audio enclosure URL to fetch.
func enclosureURLFromDraft(draft *storage.KnowledgeObject) string {
	if draft.Metadata != nil {
		if u, _ := draft.Metadata["enclosure_url"].(string); isHTTPURL(u) {
			return strings.TrimSpace(u)
		}
		if data, _ := draft.Metadata[storageutil.MetadataDataKey].(map[string]any); data != nil {
			if u, _ := data["enclosure_url"].(string); isHTTPURL(u) {
				return strings.TrimSpace(u)
			}
			if fi, _ := data[storageutil.FeedItemDataKey].(map[string]any); fi != nil {
				if u, _ := fi["enclosure_url"].(string); isHTTPURL(u) {
					return strings.TrimSpace(u)
				}
			}
		}
	}
	if isHTTPURL(draft.RawContent) {
		return strings.TrimSpace(draft.RawContent)
	}
	if isHTTPURL(draft.Source) {
		return strings.TrimSpace(draft.Source)
	}
	return ""
}

// preserveEpisodeMetadata copies feed-supplied show notes and episode labels
// from Metadata["data"] onto top-level episode metadata without touching
// RawContent or TextContent.
func preserveEpisodeMetadata(md map[string]any) {
	data, _ := md[storageutil.MetadataDataKey].(map[string]any)
	if data == nil {
		return
	}
	fi, _ := data[storageutil.FeedItemDataKey].(map[string]any)
	copyStr := func(dstKey string, sources ...map[string]any) {
		if existing, _ := md[dstKey].(string); strings.TrimSpace(existing) != "" {
			return
		}
		for _, src := range sources {
			if src == nil {
				continue
			}
			if v, _ := src[dstKey].(string); strings.TrimSpace(v) != "" {
				md[dstKey] = v
				return
			}
		}
	}
	copyStr("show_notes", fi, data)
	copyStr("enclosure_type", fi, data)
	if _, ok := md["description"]; !ok {
		if sn, _ := md["show_notes"].(string); strings.TrimSpace(sn) != "" {
			md["description"] = sn
		}
	}
}

// verifyAudioResponse validates the HTTP Content-Type against audio/* or
// octet-stream with a recognized audio extension on the URL path.
func verifyAudioResponse(rawCT, finalURL, origURL string) (contentType, ext string, err error) {
	mt := normalizedMediaType(rawCT)
	urlExt, hasURLExt := audioExtFromURL(finalURL)
	if !hasURLExt {
		urlExt, hasURLExt = audioExtFromURL(origURL)
	}

	if strings.HasPrefix(mt, "audio/") {
		if hasURLExt {
			return mt, urlExt, nil
		}
		if mapped, ok := audioMIMEToExt[mt]; ok {
			return mt, mapped, nil
		}
		return mt, ".audio", nil
	}

	if (mt == "" || mt == mimeOctetStream || mt == "binary/octet-stream") && hasURLExt {
		return audioEnclosureExtensions[urlExt], urlExt, nil
	}

	return "", "", fmt.Errorf(
		"enclosure_fetcher: rejected non-audio content-type %q for %s (expected audio/*)",
		rawCT, origURL,
	)
}

func normalizedMediaType(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	mt, _, err := mime.ParseMediaType(raw)
	if err != nil {
		// Fall back to pre-semicolon token when parameters are malformed.
		mt = strings.TrimSpace(strings.SplitN(raw, ";", 2)[0])
	}
	return strings.ToLower(mt)
}

func audioExtFromURL(rawURL string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if _, ok := audioEnclosureExtensions[ext]; ok {
		return ext, true
	}
	return "", false
}

func enclosureFileName(finalURL, origURL, ext string) string {
	for _, raw := range []string{finalURL, origURL} {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		base := path.Base(u.Path)
		if base != "" && base != "." && base != "/" {
			if _, ok := audioEnclosureExtensions[strings.ToLower(path.Ext(base))]; ok {
				return base
			}
		}
	}
	return "enclosure" + ext
}

// downloadBoundedToTemp streams at most maxBytes+1 bytes from body into a
// private temp file while computing SHA-256. Oversized or empty responses
// remove the temp file immediately and return a PermanentError.
func downloadBoundedToTemp(ctx context.Context, body io.Reader, maxBytes int64, rawURL string) (tmpPath string, size int64, digest string, err error) {
	dir, derr := pipeline.ScratchDir(ctx, "ctxt-enclosure-*")
	var f *os.File
	if derr == nil {
		f, err = os.CreateTemp(dir, "audio-*")
	} else {
		f, err = os.CreateTemp("", "ctxt-enclosure-*")
	}
	if err != nil {
		return "", 0, "", fmt.Errorf("enclosure_fetcher: create temp file: %w", err)
	}
	tmpPath = f.Name()
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	h := sha256.New()
	n, cerr := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxBytes+1))
	if cerr != nil {
		cleanup()
		return "", 0, "", &pipeline.FetchError{
			Host: pipeline.FetchHost(rawURL),
			Err:  fmt.Errorf("enclosure_fetcher: read body: %w", cerr),
		}
	}
	if n > maxBytes {
		cleanup()
		return "", 0, "", pipeline.Permanent(fmt.Errorf(
			"enclosure_fetcher: enclosure exceeds enclosure_max_bytes (%d bytes) for %s",
			maxBytes, rawURL,
		))
	}
	if n == 0 {
		cleanup()
		return "", 0, "", pipeline.Permanent(fmt.Errorf("enclosure_fetcher: empty enclosure body for %s", rawURL))
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0, "", fmt.Errorf("enclosure_fetcher: close temp file: %w", err)
	}
	return tmpPath, n, hex.EncodeToString(h.Sum(nil)), nil
}

func putTempBlob(ctx context.Context, store storage.BlobStore, tmpPath string, orig blob.Original) error {
	f, err := os.Open(tmpPath) // #nosec G304 -- private temp file created by downloadBoundedToTemp
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return store.Put(ctx, orig.Key, f, storage.BlobMeta{
		ContentType: orig.ContentType,
		Size:        orig.Size,
		ContentHash: orig.SHA256,
	})
}
