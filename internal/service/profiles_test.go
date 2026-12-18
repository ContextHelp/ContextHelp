package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// profilesFixture is one profile setting every field and one setting
// none, with "full" the instance default through profile.default.
func profilesFixture() config.ProfileConfig {
	return config.ProfileConfig{
		Default: "full",
		Profiles: map[string]config.FocusProfile{
			"full": {
				Description:       "Every field",
				Tags:              []string{"job", "team"},
				MentionNamespaces: []string{"person", "org"},
				RerankBoosts:      map[string]float64{"decision": 1.5},
				SearchStrategy: config.ProfileSearchStrategy{
					Mode:          "hybrid",
					RRF:           config.RRFConfig{K: 7, FTSWeight: 0.3, VectorWeight: 0.7},
					CandidatePool: config.CandidatePoolConfig{FTS: 20, Vector: 30},
					MinScore:      0.25,
				},
				Schema: config.ProfileSchema{
					Version:             3,
					EntityTypes:         []string{"decision"},
					TopicVocabulary:     []string{"security"},
					ClassificationRules: []config.ClassificationRule{{Pattern: "(?i)deploy", Type: "task"}},
				},
			},
			"bare": {},
		},
	}
}

// Profiles returns every definition field, sorted by slug, collections
// never nil, inherit sentinels verbatim.
func TestProfilesReturnsFullDefinitionsSorted(t *testing.T) {
	svc := newTestService(t)
	svc.Cfg.Profile = profilesFixture()

	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 2)

	bare, full := got[0], got[1]
	assert.Equal(t, "bare", bare.Slug)
	assert.False(t, bare.Default)
	assert.NotNil(t, bare.Tags)
	assert.NotNil(t, bare.MentionNamespaces)
	assert.NotNil(t, bare.RerankBoosts)
	assert.NotNil(t, bare.Schema.EntityTypes)
	assert.NotNil(t, bare.Schema.TopicVocabulary)
	assert.NotNil(t, bare.Schema.ClassificationRules)
	assert.Equal(t, ProfileSearchStrategy{}, bare.SearchStrategy)

	assert.Equal(t, Profile{
		Slug:              "full",
		Description:       "Every field",
		Tags:              []string{"job", "team"},
		Default:           true,
		MentionNamespaces: []string{"person", "org"},
		RerankBoosts:      map[string]float64{"decision": 1.5},
		SearchStrategy: ProfileSearchStrategy{
			Mode:          "hybrid",
			RRF:           ProfileRRF{K: 7, FTSWeight: 0.3, VectorWeight: 0.7},
			CandidatePool: ProfileCandidatePool{FTS: 20, Vector: 30},
			MinScore:      0.25,
		},
		Schema: config.ProfileSchema{
			Version:             3,
			EntityTypes:         []string{"decision"},
			TopicVocabulary:     []string{"security"},
			ClassificationRules: []config.ClassificationRule{{Pattern: "(?i)deploy", Type: "task"}},
		},
		// The row's version: a hash of the row above; a change to the
		// hash input or to any field changes it.
		ETag: "ea270b9899360418b00bb18fbb84ea4b",
	}, full)
}

// The inline `default: true` spelling marks the row default too.
func TestProfilesInlineDefault(t *testing.T) {
	svc := newTestService(t)
	svc.Cfg.Profile = config.ProfileConfig{Profiles: map[string]config.FocusProfile{
		"b": {Default: true}, "a": {},
	}}
	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.False(t, got[0].Default)
	assert.True(t, got[1].Default)
}

// No profiles configured: an empty list, never nil.
func TestProfilesEmpty(t *testing.T) {
	svc := newTestService(t)
	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got)
}

// Suggest and Profiles read the same source: a profile Profiles lists
// is one Suggest accepts, and one it does not list Suggest refuses.
func TestSuggestAndProfilesReadOneSource(t *testing.T) {
	svc := newTestService(t)
	svc.Cfg.Profile = profilesFixture()
	listed, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	for _, p := range listed {
		prof, err := svc.checkSuggest(ownerCtx(), &SuggestRequest{Kind: SuggestKindTag, Content: "x", Profile: p.Slug})
		require.NoError(t, err, p.Slug)
		assert.Equal(t, p.Tags, append([]string{}, prof.Tags...), p.Slug)
	}
	_, err = svc.checkSuggest(ownerCtx(), &SuggestRequest{Kind: SuggestKindTag, Content: "x", Profile: "unlisted"})
	assert.ErrorIs(t, err, ErrInvalidSuggest)
}

// snapshotOf returns a snapshot func handing out cfg.
func snapshotOf(cfg *config.Config) func() *config.Config {
	return func() *config.Config { return cfg }
}

// With a config snapshot set, Profiles and Suggest read its definitions
// and default, not the service's config copy.
func TestConfigSnapshotReplacesConfigCopy(t *testing.T) {
	svc := newTestService(t)
	svc.Cfg.Profile = config.ProfileConfig{
		Default:  "stale",
		Profiles: map[string]config.FocusProfile{"stale": {Description: "copy"}},
	}
	WithConfigSnapshot(snapshotOf(&config.Config{Profile: config.ProfileConfig{
		Default:  "live",
		Profiles: map[string]config.FocusProfile{"live": {Description: "from snapshot", Tags: []string{"t"}}},
	}}))(svc)

	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "live", got[0].Slug)
	assert.Equal(t, "from snapshot", got[0].Description)
	assert.True(t, got[0].Default)

	_, err = svc.checkSuggest(ownerCtx(), &SuggestRequest{Kind: SuggestKindTag, Content: "x", Profile: "live"})
	require.NoError(t, err)
	_, err = svc.checkSuggest(ownerCtx(), &SuggestRequest{Kind: SuggestKindTag, Content: "x", Profile: "stale"})
	assert.ErrorIs(t, err, ErrInvalidSuggest)
}

// Each call reads the current snapshot: after a swap the next call
// answers from the new one. One profile is the implicit default; a
// second one drops it.
func TestProfilesReadCurrentSnapshot(t *testing.T) {
	svc := newTestService(t)
	cur := &config.Config{Profile: config.ProfileConfig{Profiles: map[string]config.FocusProfile{"ops": {Description: "Ops"}}}}
	WithConfigSnapshot(func() *config.Config { return cur })(svc)

	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.True(t, got[0].Default, "the only profile is the implicit default")

	cur = &config.Config{Profile: config.ProfileConfig{Profiles: map[string]config.FocusProfile{
		"ops": {Description: "Ops, renamed"}, "growth": {},
	}}}
	got, err = svc.Profiles(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "Ops, renamed", got[1].Description)
	assert.False(t, got[0].Default || got[1].Default, "a second profile drops the implicit default")
}

// The operator's start choice holds across snapshots; "" means none.
func TestStartDefaultProfileHolds(t *testing.T) {
	svc := newTestService(t)
	WithConfigSnapshot(snapshotOf(&config.Config{Profile: config.ProfileConfig{
		Default:  "ops",
		Profiles: map[string]config.FocusProfile{"ops": {}, "growth": {}},
	}}))(svc)

	WithStartDefaultProfile("growth")(svc)
	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	assert.True(t, got[0].Default, "growth")
	assert.False(t, got[1].Default, "ops")

	WithStartDefaultProfile("")(svc)
	got, err = svc.Profiles(t.Context())
	require.NoError(t, err)
	assert.False(t, got[0].Default || got[1].Default, "an explicit none holds")
}

// Profiles lists namespaced names under their full name, sorted with
// the plain ones.
func TestProfilesListsNamespacedNames(t *testing.T) {
	svc := newTestService(t)
	svc.Cfg.Profile = config.ProfileConfig{Default: "acme:writer", Profiles: map[string]config.FocusProfile{
		"acme:writer": {}, "acme:planner": {}, "ops": {}, "acme": {},
	}}
	got, err := svc.Profiles(t.Context())
	require.NoError(t, err)
	var slugs []string
	for _, p := range got {
		slugs = append(slugs, p.Slug)
		assert.Equal(t, p.Slug == "acme:writer", p.Default, p.Slug)
	}
	assert.Equal(t, []string{"acme", "acme:planner", "acme:writer", "ops"}, slugs)
}
