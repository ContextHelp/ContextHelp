package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/auth/authtest"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// getProfiles fetches GET /api/v1/profiles from a router built with rc
// and returns the status and raw body.
func getProfiles(t *testing.T, rc RouterConfig, bearer string) (int, []byte) {
	t.Helper()
	bundle := newTestServerBundle(t)
	defer bundle.Close()
	router := NewRouterWithConfig(bundle.svc, rc)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/profiles", nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func TestListProfiles_EmptyConfig(t *testing.T) {
	code, body := getProfiles(t, RouterConfig{}, "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, `[]`, string(body))
}

func TestListProfiles_SortedWithDefault(t *testing.T) {
	rc := RouterConfig{Profiles: config.ProfileConfig{
		Default: "work",
		Profiles: map[string]config.FocusProfile{
			"work":     {Description: "Day job", Tags: []string{"job", "team"}},
			"personal": {Description: "Home"},
		},
	}}
	code, body := getProfiles(t, rc, "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, `[
		{"slug":"personal","description":"Home","tags":[],"default":false},
		{"slug":"work","description":"Day job","tags":["job","team"],"default":true}
	]`, string(body))
}

func TestListProfiles_InlineDefault(t *testing.T) {
	rc := RouterConfig{Profiles: config.ProfileConfig{
		Profiles: map[string]config.FocusProfile{
			"b": {Default: true},
			"a": {},
		},
	}}
	code, body := getProfiles(t, rc, "")
	require.Equal(t, http.StatusOK, code, string(body))
	var got []profileDTO
	require.NoError(t, json.Unmarshal(body, &got))
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Slug)
	assert.False(t, got[0].Default)
	assert.Equal(t, "b", got[1].Slug)
	assert.True(t, got[1].Default)
}

func TestListProfiles_RequiresAuth(t *testing.T) {
	rc := RouterConfig{
		Auth:     testChain(t),
		Profiles: config.ProfileConfig{Profiles: map[string]config.FocusProfile{"work": {}}},
	}
	code, _ := getProfiles(t, rc, "")
	assert.Equal(t, http.StatusUnauthorized, code)

	code, body := getProfiles(t, rc, "tok-valid-fixture-0123456789abcdef0123456789")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, `[{"slug":"work","description":"","tags":[],"default":false}]`, string(body))
}

// An owner token holding every scope but read:objects is refused with
// 403 INSUFFICIENT_SCOPE naming read:objects, and sees no profile.
func TestListProfiles_RequiresReadObjects(t *testing.T) {
	all := authn.ScopesForRoles([]string{authn.RoleAdmin})
	require.Contains(t, all, authn.ScopeReadObjects)
	scopes := slices.DeleteFunc(slices.Clone(all), func(s authn.Scope) bool {
		return s == authn.ScopeReadObjects
	})
	rc := RouterConfig{
		Auth:     authtest.Fixed(&authn.Principal{ID: storage.OwnerPrincipal, Kind: storage.PrincipalKindOwner, Scopes: scopes}),
		Profiles: config.ProfileConfig{Profiles: map[string]config.FocusProfile{"work": {}}},
	}
	code, body := getProfiles(t, rc, "any")
	require.Equal(t, http.StatusForbidden, code, string(body))
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(body, &env), string(body))
	assert.Equal(t, CodeInsufficientScope, env.Error.Code)
	assert.Equal(t, string(authn.ScopeReadObjects), env.Error.Details["required_scope"])
	assert.NotContains(t, string(body), "work")
}
