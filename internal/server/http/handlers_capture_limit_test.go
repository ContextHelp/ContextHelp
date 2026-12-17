package http

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// POST /capture/{page,selection,element} read at most the analyze body
// limit, as /capture/item does: over it on a protected instance is 413
// PAYLOAD_TOO_LARGE and no job is queued; a private instance has no
// transport limit (an element capture's contents still have their own
// total, refused as 400).
func TestCapturePageSelectionElement_BodyLimit(t *testing.T) {
	const capBytes = 1 << 20
	big := strings.Repeat("a", capBytes+(4<<20)) // past the limit and its headroom
	bodies := map[string]map[string]any{
		"/api/v1/capture/page":      {"url": "https://limit.example/page", "content": big},
		"/api/v1/capture/selection": {"url": "https://limit.example/sel", "selection": big},
		"/api/v1/capture/element":   {"url": "https://limit.example/el", "elements": bigElements(len(big))},
	}
	for path, body := range bodies {
		private := http.StatusAccepted
		if path == "/api/v1/capture/element" {
			private = http.StatusBadRequest
		}
		for _, tc := range []struct {
			access string
			want   int
		}{
			{config.AccessProtected, http.StatusRequestEntityTooLarge},
			{config.AccessPrivate, private},
		} {
			t.Run(path+"/"+tc.access, func(t *testing.T) {
				ts := newTestServerBundle(t)
				defer ts.Close()
				ts.svc.Cfg.Server.Access = tc.access
				ts.svc.Cfg.Server.MaxAnalyzeBytes = capBytes
				code, resp := postCapture(t, ts, path, body)
				require.Equal(t, tc.want, code, "%.300v", resp)
				if tc.want == http.StatusBadRequest {
					assert.Contains(t, resp["raw"], "elements total")
					assert.Equal(t, map[string]any{"field": "elements"}, errorDetails(t, resp["raw"]))
					assert.Equal(t, 0, countJobs(t, ts))
				}
				if tc.want != http.StatusRequestEntityTooLarge {
					return
				}
				var e ErrorEnvelope
				require.NoError(t, json.Unmarshal([]byte(resp["raw"]), &e), "%.300v", resp)
				assert.Equal(t, "PAYLOAD_TOO_LARGE", e.Error.Code)
				assert.Equal(t, 0, countJobs(t, ts))
			})
		}
	}
}

// bigElements is as many elements, each within the per-element limit, as
// carry n bytes of content together.
func bigElements(n int) []map[string]any {
	var out []map[string]any
	for i := 0; n > 0; i++ {
		size := min(n, service.MaxCaptureElementBytes)
		out = append(out, map[string]any{"selector": fmt.Sprintf("#part-%d", i), "content": strings.Repeat("a", size)})
		n -= size
	}
	return out
}

// POST /capture/element reads at most service.MaxCaptureElementBodyBytes
// on every instance, private ones included: past it is 413
// PAYLOAD_TOO_LARGE before the body is decoded, and nothing is queued. The
// largest body the per-element limits allow is under it.
func TestCaptureElement_BodyCapOnEveryInstance(t *testing.T) {
	for _, access := range []string{config.AccessPrivate, config.AccessProtected} {
		t.Run(access, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			ts.svc.Cfg.Server.Access = access
			ts.svc.Cfg.Server.MaxAnalyzeBytes = 0
			over := map[string]any{"url": "https://limit.example/el", "elements": []any{
				map[string]any{"selector": "#a", "content": strings.Repeat("a", service.MaxCaptureElementBodyBytes)},
			}}
			code, resp := postCapture(t, ts, "/api/v1/capture/element", over)
			require.Equal(t, http.StatusRequestEntityTooLarge, code, "%.300v", resp)
			var e ErrorEnvelope
			require.NoError(t, json.Unmarshal([]byte(resp["raw"]), &e), "%.300v", resp)
			assert.Equal(t, "PAYLOAD_TOO_LARGE", e.Error.Code)
			assert.Equal(t, "request body over the element capture limit", e.Error.Message)
			assert.Equal(t, 0, countJobs(t, ts))
		})
	}
	t.Run("largest allowed elements fit", func(t *testing.T) {
		ts := newTestServerBundle(t)
		defer ts.Close()
		ts.svc.Cfg.Server.Access = config.AccessPrivate
		elems := make([]any, service.MaxCaptureElements)
		for i := range elems {
			sel := fmt.Sprintf("#e%d", i)
			elems[i] = map[string]any{
				"selector": sel + strings.Repeat("x", service.MaxCaptureSelectorBytes-len(sel)),
				"content":  strings.Repeat("a", service.MaxCaptureElementBytes),
				"heading":  strings.Repeat("é", service.MaxCaptureHeadingRunes),
			}
		}
		code, resp := postCapture(t, ts, "/api/v1/capture/element", map[string]any{"url": "https://limit.example/el", "elements": elems})
		assert.NotEqual(t, http.StatusRequestEntityTooLarge, code, "%.300v", resp)
	})
}
