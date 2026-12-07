package http

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

// sendTagJSON sends body as JSON and returns the status and raw body.
func sendTagJSON(t *testing.T, method, url string, body any) (int, []byte) {
	t.Helper()
	b, err := json.Marshal(body)
	require.NoError(t, err)
	req, err := http.NewRequest(method, url, bytes.NewReader(b))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func labelsOf(tags []storage.Tag) []string {
	var out []string
	for _, tg := range tags {
		out = append(out, tg.Label)
	}
	return out
}

// The shared table over the HTTP JSON layer: the REST hints array on the
// raw analyze path and the inbox, and PATCH tags.
func TestTagRuleOverHTTP(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	objects := ts.svc.Store(ownerCtx()).Objects()
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			status, raw := sendTagJSON(t, http.MethodPost, ts.URL+"/api/v1/analyze", map[string]any{
				"content": "http raw " + tc.Name, "type": "text", "raw": true, "hints": []string{tc.In},
			})
			require.Equal(t, http.StatusAccepted, status, string(raw))
			var acc struct {
				ObjectID string `json:"object_id"`
			}
			require.NoError(t, json.Unmarshal(raw, &acc))
			require.NotEmpty(t, acc.ObjectID, string(raw))
			obj, err := objects.Get(ownerCtx(), acc.ObjectID)
			require.NoError(t, err)
			if got := labelsOf(obj.Tags); !slices.Equal(got, tc.Want) {
				t.Errorf("analyze hints [%q] stored %q, want %q", tc.In, got, tc.Want)
			}

			status, raw = sendTagJSON(t, http.MethodPost, ts.URL+"/api/v1/inbox", map[string]any{
				"content": "http inbox " + tc.Name, "hints": []string{tc.In},
			})
			require.Equal(t, http.StatusCreated, status, string(raw))
			var item storage.KnowledgeObject
			require.NoError(t, json.Unmarshal(raw, &item))
			if got := labelsOf(item.Tags); !slices.Equal(got, tc.Want) {
				t.Errorf("inbox hints [%q] stored %q, want %q", tc.In, got, tc.Want)
			}

			status, raw = sendTagJSON(t, http.MethodPatch, ts.URL+"/api/v1/objects/"+acc.ObjectID, map[string]any{"tags": []string{tc.In}})
			if tc.Want == nil {
				require.Equal(t, http.StatusBadRequest, status, string(raw))
				require.Contains(t, string(raw), "name no tag")
				return
			}
			require.Equal(t, http.StatusOK, status, string(raw))
			obj, err = objects.Get(ownerCtx(), acc.ObjectID)
			require.NoError(t, err)
			if got := labelsOf(obj.Tags); !slices.Equal(got, tc.Want) {
				t.Errorf("PATCH tags [%q] stored %q, want %q", tc.In, got, tc.Want)
			}
		})
	}
}

// Every entry point over HTTP refuses a request holding a refused tag,
// whole, with a 400 naming the problem, the raw bytes never echoed.
func TestTagRuleRefusalsOverHTTP(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()
	objects := ts.svc.Store(ownerCtx()).Objects()
	status, raw := sendTagJSON(t, http.MethodPost, ts.URL+"/api/v1/analyze", map[string]any{
		"content": "patch target", "type": "text", "raw": true, "hints": []string{"keep"},
	})
	require.Equal(t, http.StatusAccepted, status, string(raw))
	var acc struct {
		ObjectID string `json:"object_id"`
	}
	require.NoError(t, json.Unmarshal(raw, &acc))
	require.NotEmpty(t, acc.ObjectID, string(raw))

	for _, tc := range taglabeltest.InvalidCases {
		t.Run(tc.Name, func(t *testing.T) {
			for _, req := range []struct {
				method, path string
				body         map[string]any
			}{
				{http.MethodPost, "/api/v1/analyze", map[string]any{"content": "x " + tc.Name, "type": "text", "raw": true, "hints": []string{tc.In}}},
				{http.MethodPost, "/api/v1/analyze", map[string]any{"content": "y " + tc.Name, "type": "text", "hints": []string{tc.In}}},
				{http.MethodPost, "/api/v1/pipelines/enqueue", map[string]any{"content": "z " + tc.Name, "type": "text", "hints": []string{tc.In}}},
				{http.MethodPost, "/api/v1/inbox", map[string]any{"content": "w " + tc.Name, "hints": []string{tc.In}}},
				{http.MethodPatch, "/api/v1/objects/" + acc.ObjectID, map[string]any{"tags": []string{tc.In}}},
			} {
				status, raw := sendTagJSON(t, req.method, ts.URL+req.path, req.body)
				if status != http.StatusBadRequest {
					t.Errorf("%s %s: status %d, want 400: %s", req.method, req.path, status, raw)
					continue
				}
				var env ErrorEnvelope
				require.NoError(t, json.Unmarshal(raw, &env))
				for _, w := range tc.Want {
					if !strings.Contains(env.Error.Message, w) {
						t.Errorf("%s %s: message %q does not hold %q", req.method, req.path, env.Error.Message, w)
					}
				}
				if strings.ContainsFunc(env.Error.Message, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
					t.Errorf("%s %s: message %q echoes raw bytes", req.method, req.path, env.Error.Message)
				}
			}
		})
	}
	obj, err := objects.Get(ownerCtx(), acc.ObjectID)
	require.NoError(t, err)
	require.Equal(t, []string{"keep"}, labelsOf(obj.Tags), "a refused patch must not write")

	// [] is the one way to clear every tag.
	status, raw = sendTagJSON(t, http.MethodPatch, ts.URL+"/api/v1/objects/"+acc.ObjectID, map[string]any{"tags": []string{}})
	require.Equal(t, http.StatusOK, status, string(raw))
	obj, err = objects.Get(ownerCtx(), acc.ObjectID)
	require.NoError(t, err)
	require.Empty(t, obj.Tags)
}
