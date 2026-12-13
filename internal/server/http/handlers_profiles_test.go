package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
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
