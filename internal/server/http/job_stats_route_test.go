package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// The route row naming "job stats" answers the owner and refuses a
// non-owner reader with 403 and no count. Past the route's owner-only
// gate, the handler itself refuses a restricted viewer with FORBIDDEN.
func TestJobStatsRoute(t *testing.T) {
	var row *RouteSpec
	for _, rt := range APIRouteSpecs() {
		if rt.CLI == "job stats" {
			row = &rt
		}
	}
	require.NotNil(t, row, "no route row names job stats")
	assert.Equal(t, http.MethodGet, row.Method)
	path := "/api/v1" + row.Pattern

	e := newCapabilityEnv(t)
	code, body := e.do(t, http.MethodGet, path, capColleagueToken)
	assert.Equal(t, http.StatusForbidden, code, "%s", body)
	var refused map[string]any
	require.NoError(t, json.Unmarshal(body, &refused))
	assert.Equal(t, []string{"error"}, topKeys(refused), "a refusal carries no stats: %s", body)

	code, body = e.do(t, http.MethodGet, path, capOwnerToken)
	require.Equal(t, http.StatusOK, code, "%s", body)
	var stats service.JobStats
	require.NoError(t, json.Unmarshal(body, &stats))
	assert.Equal(t, service.MaxPending, stats.Queue.MaxPending)
	assert.Equal(t, service.PerScopePerMinute, stats.Thresholds.PrincipalPerMin)

	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_x"})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(sharing.WithViewer(context.Background(), v))
	rec := httptest.NewRecorder()
	GetJobStats(e.svc)(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
	assert.Equal(t, "FORBIDDEN", env.Error.Code)
	assert.Empty(t, env.Error.Details)
}

func topKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
