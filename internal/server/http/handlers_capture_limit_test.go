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
// limit.
func TestCapturePageSelectionElement_BodyLimit(t *testing.T) {
	const capBytes = 1 << 20
	big := strings.Repeat("a", capBytes+(4<<20)) // past the limit and its headroom
	bodies := map[string]map[string]any{
		"/api/v1/capture/page":      {"url": "https://limit.example/page", "content": big},
		"/api/v1/capture/selection": {"url": "https://limit.example/sel", "selection": big},
		"/api/v1/capture/element":   {"url": "https://limit.example/el", "elements": bigElements(len(big))},
	}
	for path, body := range bodies {
		for _, tc := range []struct {
			access string
			want   int
		}{
			{config.AccessProtected, http.StatusRequestEntityTooLarge},
			{config.AccessPrivate, http.StatusAccepted},
		} {
			t.Run(path+"/"+tc.access, func(t *testing.T) {
				ts := newTestServerBundle(t)
				defer ts.Close()
				ts.svc.Cfg.Server.Access = tc.access
				ts.svc.Cfg.Server.MaxAnalyzeBytes = capBytes
				code, resp := postCapture(t, ts, path, body)
				require.Equal(t, tc.want, code, "%.300v", resp)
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
