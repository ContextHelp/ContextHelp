package http

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A malformed list query is a 400, not a silently different list.
func TestListLateralCandidatesRefusesBadQueries(t *testing.T) {
	ts := roleServer(t)
	admin := "tok-admin-fixture-0123456789abcdef0123456789"
	for _, q := range []string{"limit=abc", "min_discoveries=x", "limit=-1", "min_discoveries=-1", "state=sleeping", "after=not-a-cursor"} {
		resp, out := roleDo(t, http.MethodGet, ts.URL+"/api/v1/lateral/candidates?"+q, admin, nil)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "%s: %s", q, out)
	}
	resp, out := roleDo(t, http.MethodGet, ts.URL+"/api/v1/lateral/candidates?state=probationary&min_discoveries=2&limit=5", admin, nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "%s", out)
}
