package http

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A selection and an element map their body onto the same submission:
// the endpoint's own content field is required under its own code, the
// text is ingested as text under the URL as source on the named
// pipeline, the expiry fields reach the job, the capture is linked to
// the page object of the URL (titled by the body), and an encryption
// request is honored (refused here: no key provider).
func TestCapture_FragmentEndpointsMapBody(t *testing.T) {
	cases := []struct {
		name, path, field, missingCode string
		extra                          map[string]any
	}{
		{"selection", "/api/v1/capture/selection", "selection", "MISSING_SELECTION", nil},
		{"element", "/api/v1/capture/element", "elements", "MISSING_ELEMENTS", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			u := "https://example.com/" + tc.name
			body := func() map[string]any {
				b := map[string]any{"url": u, "title": "Title " + tc.name, "pipeline": "text.short"}
				for k, v := range tc.extra {
					b[k] = v
				}
				return b
			}

			code, resp := postCapture(t, ts, tc.path, body())
			require.Equal(t, http.StatusBadRequest, code)
			assert.Contains(t, resp["raw"], `"code":"`+tc.missingCode+`"`)

			expires := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
			b := body()
			b[tc.field] = fragmentField(tc.field, "fragment text from "+tc.name)
			b["expires_at"] = expires.Format(time.RFC3339)
			b["expiry_scope"] = "names"
			code, resp = postCapture(t, ts, tc.path, b)
			require.Equal(t, http.StatusAccepted, code, "%v", resp)
			job, err := ts.svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), resp["job_id"])
			require.NoError(t, err)
			require.NotNil(t, job)
			assert.Equal(t, "ingest:text", job.Type)
			assert.Equal(t, u, job.Source)
			assert.Equal(t, "text.short", job.Pipeline)
			require.NotNil(t, job.UserExpiresAt)
			assert.True(t, expires.Equal(*job.UserExpiresAt), "UserExpiresAt = %v", job.UserExpiresAt)
			assert.Equal(t, "names", job.UserExpiryScope)
			stub := objectBySourceKey(t, ts, u)
			require.NotNil(t, stub, "no page object for the URL")
			assert.Equal(t, stub.ID, job.UserPartOf)
			assert.Equal(t, []string{"Title " + tc.name}, stub.Summaries)

			b = body()
			b[tc.field] = fragmentField(tc.field, "encrypted fragment from "+tc.name)
			b["encrypt"] = true
			code, resp = postCapture(t, ts, tc.path, b)
			assert.NotEqual(t, http.StatusAccepted, code, "%v", resp)
			assert.True(t, strings.Contains(resp["raw"], "ANALYZE_FAILED"), "%v", resp)
		})
	}
}

// fragmentField is the body value carrying text: the text itself, or for
// elements one element holding it.
func fragmentField(field, text string) any {
	if field == "elements" {
		return []map[string]any{{"selector": "#main", "content": text}}
	}
	return text
}
