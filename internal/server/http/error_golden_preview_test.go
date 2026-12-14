package http

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
)

// gPreview posts body to POST /capture/preview through e's router.
func gPreview(e *gEnv, body any) *httptest.ResponseRecorder {
	return e.do(http.MethodPost, "/api/v1/capture/preview", body)
}

// gPreviewVia posts body to a preview server built with opts, whose fetch
// steps may reach local test servers.
func gPreviewVia(t *testing.T, opts builtins.BuildOpts, body any) *httptest.ResponseRecorder {
	t.Helper()
	ts := newPreviewServer(t, opts)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/capture/preview", gBody(body))
	req.Host = "127.0.0.1"
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("Content-Type", "application/json")
	ts.Config.Handler.ServeHTTP(rr, req)
	return rr
}

func goldenPreviewRows() []gRow {
	return []gRow{
		{"V1", 400, "BAD_REQUEST", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreview(e, map[string]any{"url": "https://example.com/a", "content": "c"})
		}},
		{"V2", 400, "MISSING_URL", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreview(e, map[string]any{})
		}},
		{"V3", 400, "INVALID_URL", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreview(e, map[string]any{"url": "file:///etc/passwd"})
		}},
		{"V4", 422, "PIPELINE_NOT_FOUND", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreview(e, map[string]any{"url": "https://example.com/a", "pipeline": "no.such"})
		}},
		{"V5", 409, "CONFLICT", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			seedArchivedPipeline(t, e)
			return gPreview(e, map[string]any{"url": "https://example.com/a", "pipeline": "user.archived"})
		}},
		{"V6", 422, "PIPELINE_NOT_PREVIEWABLE", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreview(e, map[string]any{"url": "https://example.com/a", "pipeline": "text.short"})
		}},
		{"V7", 422, "FETCH_BLOCKED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreviewVia(t, builtins.BuildOpts{}, map[string]any{"url": "http://127.0.0.1:1/admin"})
		}},
		{"V8", 422, "FETCH_TOO_LARGE", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				for range 16 {
					_, _ = w.Write(bytes.Repeat([]byte("word "), 256))
					w.(http.Flusher).Flush()
				}
			}))
			t.Cleanup(big.Close)
			guard := safefetch.New(safefetch.Options{
				Policy:           safefetch.Policy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
				MaxResponseBytes: 4096,
			})
			return gPreviewVia(t, builtins.BuildOpts{FetchGuard: guard}, map[string]any{"url": big.URL + "/huge"})
		}},
		{"V9", 502, "FETCH_FAILED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
			t.Cleanup(gone.Close)
			return gPreviewVia(t, builtins.BuildOpts{FetchGuard: loopbackGuard()}, map[string]any{"url": gone.URL + "/missing"})
		}},
		// PreviewCapture wraps every failure in a sentinel the writer
		// maps: no request reaches the default branch, so the row drives
		// the route's error writer with an unclassified error.
		{"V10", 500, "PREVIEW_FAILED", func(t *testing.T, e *gEnv) *httptest.ResponseRecorder {
			return gPreviewWriter(errGoldenInternal)
		}},
	}
}

// gPreviewWriter answers err as POST /capture/preview's handler would:
// the service wraps every preview failure in a sentinel the table maps,
// so no request reaches the 500 through the route.
func gPreviewWriter(err error) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	previewErrors.write(rr, httptest.NewRequest(http.MethodPost, "/api/v1/capture/preview", nil), err)
	return rr
}
