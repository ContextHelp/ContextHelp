package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
)

// The profile writes are the owner's: the capability layer refuses a
// restricted viewer on every one of them with 403 NOT_SHARED, whatever
// its grants open (every search mode, entities, export, MCP), and the
// handler is never reached, so no service write runs.
func TestProfileWritesRefuseRestrictedViewer(t *testing.T) {
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_colleague", Grants: []sharing.Grant{{
		ID: "g", Audience: "a", Policy: sharing.Policy{
			Name: "everything-open", Data: "type!=nothing",
			Fields: map[string][]string{"note": {sharing.FieldAll}},
			Capabilities: sharing.Capabilities{
				Search: []string{sharing.SearchFTS, sharing.SearchRSQL}, Entities: true, Export: true, MCP: true,
			},
		},
	}}})
	require.NoError(t, err)
	require.False(t, v.IsUnrestricted(), "fixture: the viewer is restricted")

	for _, rt := range []struct{ method, pattern string }{
		{http.MethodPost, "/profiles"},
		{http.MethodPatch, "/profiles/{slug}"},
		{http.MethodDelete, "/profiles/{slug}"},
	} {
		ownerOnly, _, known := RouteAccess(rt.method, rt.pattern)
		require.True(t, known, "%s %s is not classified", rt.method, rt.pattern)
		assert.True(t, ownerOnly, "%s %s is not owner-only", rt.method, rt.pattern)

		reached := false
		h := RequireCapability(rt.method, rt.pattern)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
		req := httptest.NewRequest(rt.method, "/api/v1/profiles", nil)
		req = req.WithContext(sharing.WithViewer(context.Background(), v))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s", rt.method, rt.pattern)
		assert.Contains(t, rec.Body.String(), CodeNotShared, "%s %s", rt.method, rt.pattern)
		assert.False(t, reached, "%s %s reached the handler", rt.method, rt.pattern)
	}
}
