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
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// getProfiles fetches GET /api/v1/profiles from a router built with rc
// over a service whose config holds profiles, and returns the status
// and raw body.
func getProfiles(t *testing.T, rc RouterConfig, profiles config.ProfileConfig, bearer string) (int, []byte) {
	t.Helper()
	bundle := newTestServerBundle(t)
	defer bundle.Close()
	bundle.svc.Cfg.Profile = profiles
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
	code, body := getProfiles(t, RouterConfig{}, config.ProfileConfig{}, "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, `[]`, string(body))
}

func TestListProfiles_SortedWithDefault(t *testing.T) {
	profiles := config.ProfileConfig{
		Default: "work",
		Profiles: map[string]config.FocusProfile{
			"work":     {Description: "Day job", Tags: []string{"job", "team"}},
			"personal": {Description: "Home"},
		},
	}
	code, body := getProfiles(t, RouterConfig{}, profiles, "")
	require.Equal(t, http.StatusOK, code, string(body))
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(body, &rows))
	require.Len(t, rows, 2)
	for i, want := range []map[string]any{
		{"slug": "personal", "description": "Home", "tags": []any{}, "default": false},
		{"slug": "work", "description": "Day job", "tags": []any{"job", "team"}, "default": true},
	} {
		for k, v := range want {
			assert.Equal(t, v, rows[i][k], "row %d key %s", i, k)
		}
	}
}

func TestListProfiles_InlineDefault(t *testing.T) {
	profiles := config.ProfileConfig{
		Profiles: map[string]config.FocusProfile{
			"b": {Default: true},
			"a": {},
		},
	}
	code, body := getProfiles(t, RouterConfig{}, profiles, "")
	require.Equal(t, http.StatusOK, code, string(body))
	var got []service.Profile
	require.NoError(t, json.Unmarshal(body, &got))
	require.Len(t, got, 2)
	assert.Equal(t, "a", got[0].Slug)
	assert.False(t, got[0].Default)
	assert.Equal(t, "b", got[1].Slug)
	assert.True(t, got[1].Default)
}

func TestListProfiles_RequiresAuth(t *testing.T) {
	rc := RouterConfig{Auth: testChain(t)}
	profiles := config.ProfileConfig{Profiles: map[string]config.FocusProfile{"work": {}}}
	code, _ := getProfiles(t, rc, profiles, "")
	assert.Equal(t, http.StatusUnauthorized, code)

	code, body := getProfiles(t, rc, profiles, "tok-valid-fixture-0123456789abcdef0123456789")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"slug":"work"`)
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
		Auth: authtest.Fixed(&authn.Principal{ID: storage.OwnerPrincipal, Kind: storage.PrincipalKindOwner, Scopes: scopes}),
	}
	code, body := getProfiles(t, rc, config.ProfileConfig{Profiles: map[string]config.FocusProfile{"work": {}}}, "any")
	require.Equal(t, http.StatusForbidden, code, string(body))
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(body, &env), string(body))
	assert.Equal(t, CodeInsufficientScope, env.Error.Code)
	assert.Equal(t, string(authn.ScopeReadObjects), env.Error.Details["required_scope"])
	assert.NotContains(t, string(body), "work")
}

// additiveProfiles is one profile setting every field and one setting
// none; "full" is the default. MinScore -1 on "full" and 0 on "bare"
// prove both inherit spellings travel verbatim.
func additiveProfiles() config.ProfileConfig {
	return config.ProfileConfig{
		Default: "full",
		Profiles: map[string]config.FocusProfile{
			"full": {
				Description:       "Every field",
				Tags:              []string{"job"},
				MentionNamespaces: []string{"person"},
				RerankBoosts:      map[string]float64{"decision": 1.5},
				SearchStrategy: config.ProfileSearchStrategy{
					Mode:          "hybrid",
					RRF:           config.RRFConfig{K: 0, FTSWeight: 0.3, VectorWeight: 0.7},
					CandidatePool: config.CandidatePoolConfig{FTS: 20, Vector: 30},
					MinScore:      -1,
				},
				Schema: config.ProfileSchema{
					Version:             2,
					EntityTypes:         []string{"decision"},
					TopicVocabulary:     []string{"security"},
					ClassificationRules: []config.ClassificationRule{{Pattern: "(?i)deploy", Type: "task"}},
				},
			},
			"bare": {},
		},
	}
}

// Each row carries the four existing keys plus the four additive ones,
// with every nested key present, [] and {} for unset collections, and
// the inherit sentinels (rrf.k 0, min_score -1 and 0) verbatim, and its
// version (etag).
func TestListProfiles_AdditiveKeys(t *testing.T) {
	code, body := getProfiles(t, RouterConfig{}, additiveProfiles(), "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, `[
		{
			"slug": "bare", "description": "", "tags": [], "default": false,
			"mention_namespaces": [],
			"rerank_boosts": {},
			"search_strategy": {
				"mode": "",
				"rrf": {"k": 0, "fts_weight": 0, "vector_weight": 0},
				"candidate_pool": {"fts": 0, "vector": 0},
				"min_score": 0
			},
			"schema": {"version": 0, "entity_types": [], "topic_vocabulary": [], "classification_rules": []},
			"etag": "dd421dd888d52ae377ad5837dc852a5a"
		},
		{
			"slug": "full", "description": "Every field", "tags": ["job"], "default": true,
			"mention_namespaces": ["person"],
			"rerank_boosts": {"decision": 1.5},
			"search_strategy": {
				"mode": "hybrid",
				"rrf": {"k": 0, "fts_weight": 0.3, "vector_weight": 0.7},
				"candidate_pool": {"fts": 20, "vector": 30},
				"min_score": -1
			},
			"schema": {
				"version": 2,
				"entity_types": ["decision"],
				"topic_vocabulary": ["security"],
				"classification_rules": [{"pattern": "(?i)deploy", "type": "task"}]
			},
			"etag": "8e9a1eff47b3ed58c2415e16540e735b"
		}
	]`, string(body))
}

// The handler answers exactly what Service.Profiles returns.
func TestListProfiles_AnswersServiceProfiles(t *testing.T) {
	bundle := newTestServerBundle(t)
	defer bundle.Close()
	bundle.svc.Cfg.Profile = additiveProfiles()
	want, err := bundle.svc.Profiles(t.Context())
	require.NoError(t, err)
	wantJSON, err := json.Marshal(want)
	require.NoError(t, err)

	code, body := getProfiles(t, RouterConfig{}, additiveProfiles(), "")
	require.Equal(t, http.StatusOK, code, string(body))
	assert.JSONEq(t, string(wantJSON), string(body))
}

// A restricted principal holding read:objects is refused with 403
// NOT_SHARED: the route is owner-only, and the refusal carries none of
// the definition keys or values. The owner reads the same rows.
func TestListProfiles_NonOwnerRefused(t *testing.T) {
	e := newCapabilityEnv(t)
	e.svc.Cfg.Profile = additiveProfiles()

	code, body := e.do(t, http.MethodGet, "/api/v1/profiles", capColleagueToken)
	require.Equal(t, http.StatusForbidden, code, string(body))
	var env ErrorEnvelope
	require.NoError(t, json.Unmarshal(body, &env), string(body))
	assert.Equal(t, CodeNotShared, env.Error.Code)
	for _, leak := range []string{"slug", "mention_namespaces", "rerank_boosts", "search_strategy", "schema",
		"full", "Every field", "decision", "security", "deploy"} {
		assert.NotContains(t, string(body), leak)
	}

	code, body = e.do(t, http.MethodGet, "/api/v1/profiles", capOwnerToken)
	require.Equal(t, http.StatusOK, code, string(body))
	assert.Contains(t, string(body), `"mention_namespaces":["person"]`)
}

// GET /profiles lists a namespaced profile under its full name.
func TestListProfiles_NamespacedNames(t *testing.T) {
	profiles := config.ProfileConfig{Default: "acme:writer", Profiles: map[string]config.FocusProfile{
		"acme:writer": {Description: "Writer"}, "ops": {},
	}}
	code, body := getProfiles(t, RouterConfig{}, profiles, "")
	require.Equal(t, http.StatusOK, code, string(body))
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(body, &rows))
	require.Len(t, rows, 2)
	assert.Equal(t, "acme:writer", rows[0]["slug"])
	assert.Equal(t, "Writer", rows[0]["description"])
	assert.Equal(t, true, rows[0]["default"])
	assert.Equal(t, "ops", rows[1]["slug"])
}
