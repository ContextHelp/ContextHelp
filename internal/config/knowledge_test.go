package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeEntityMergeDefaultsAndFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(""), 0o644))
	cfg, err := Load("ctxt", path)
	require.NoError(t, err)
	m := cfg.Knowledge.Entities.Merge
	assert.Equal(t, 0.90, m.AutoThreshold)
	assert.Equal(t, 0.80, m.ReviewThreshold)
	assert.Equal(t, 0.92, m.JaroWinkler)
	assert.Equal(t, 8, m.Batch)
	assert.Empty(t, Validate(cfg))

	require.NoError(t, os.WriteFile(path, []byte("knowledge:\n  entities:\n    merge:\n      auto_threshold: 0.95\n      review_threshold: 0.85\n"), 0o644))
	cfg, err = Load("ctxt", path)
	require.NoError(t, err)
	assert.Equal(t, 0.95, cfg.Knowledge.Entities.Merge.AutoThreshold)
	assert.Equal(t, 0.85, cfg.Knowledge.Entities.Merge.ReviewThreshold)
	assert.Equal(t, 8, cfg.Knowledge.Entities.Merge.Batch, "an unset key keeps its default")
}

func TestKnowledgeEntityMergeValidation(t *testing.T) {
	ok := EntityMergeConfig{AutoThreshold: 0.9, ReviewThreshold: 0.8, JaroWinkler: 0.92, Batch: 8}
	assert.Empty(t, ok.Validate())
	assert.Empty(t, EntityMergeConfig{}.Validate(), "zero values mean the defaults")
	for name, m := range map[string]EntityMergeConfig{
		"threshold above 1":      {AutoThreshold: 1.2},
		"negative review":        {ReviewThreshold: -0.1},
		"review above auto":      {AutoThreshold: 0.8, ReviewThreshold: 0.9},
		"jaro-winkler above one": {JaroWinkler: 2},
		"batch too large":        {Batch: 17},
	} {
		assert.NotEmpty(t, m.Validate(), name)
	}
}

func TestKnowledgeClaimLinkDefaultsFileAndValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(""), 0o644))
	cfg, err := Load("ctxt", path)
	require.NoError(t, err)
	l := cfg.Knowledge.Claims.Link
	assert.False(t, l.CrossLanguageOnly)
	assert.Equal(t, 120, l.MaxPairs)
	assert.Equal(t, 12, l.MaxCalls)
	assert.Equal(t, 8, l.Batch)
	assert.Equal(t, 8, l.TopK)
	assert.Equal(t, 200, l.Pool)
	assert.Equal(t, 0.75, l.MinCosine)
	assert.Equal(t, 0.5, l.StructureMinCosine)
	assert.False(t, l.QuoteCosine)
	assert.Empty(t, Validate(cfg))

	require.NoError(t, os.WriteFile(path, []byte("knowledge:\n  claims:\n    link:\n      cross_language_only: true\n      max_calls: 4\n"), 0o644))
	cfg, err = Load("ctxt", path)
	require.NoError(t, err)
	assert.True(t, cfg.Knowledge.Claims.Link.CrossLanguageOnly)
	assert.Equal(t, 4, cfg.Knowledge.Claims.Link.MaxCalls)
	assert.Equal(t, 120, cfg.Knowledge.Claims.Link.MaxPairs, "an unset key keeps its default")

	bad := ClaimLinkConfig{MaxPairs: -1, Batch: 17, MinCosine: 1.5, StructureMinCosine: -0.1}
	assert.Len(t, bad.Validate(), 4)
}

func TestKnowledgeCompose_DefaultsOverrideAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ctxt.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o644))
	cfg, err := Load("ctxt", path)
	require.NoError(t, err)
	c := cfg.Knowledge.Compose
	assert.Equal(t, 0.25, c.BudgetUSD)
	assert.False(t, c.AllowHostedForShared, "hosted is denied for non-owner viewers by default")
	assert.False(t, c.LocalOnly)
	assert.Equal(t, 10, c.MaxCalls)
	assert.Equal(t, 8, c.MaxGroups)
	assert.Equal(t, 2, c.Parallel)
	assert.Equal(t, 6000, c.InputTokens)
	assert.Equal(t, 5, c.Pages)
	assert.Equal(t, 3*time.Minute, c.CallTimeout)
	assert.Empty(t, Validate(cfg))

	require.NoError(t, os.WriteFile(path, []byte("knowledge:\n  compose:\n    allow_hosted_for_shared: true\n    budget_usd: 1.5\n    max_calls: 4\n"), 0o644))
	cfg, err = Load("ctxt", path)
	require.NoError(t, err)
	assert.True(t, cfg.Knowledge.Compose.AllowHostedForShared)
	assert.Equal(t, 1.5, cfg.Knowledge.Compose.BudgetUSD)
	assert.Equal(t, 4, cfg.Knowledge.Compose.MaxCalls)
	assert.Equal(t, 8, cfg.Knowledge.Compose.MaxGroups, "an unset key keeps its default")

	bad := KnowledgeComposeConfig{MaxCalls: 51, MaxGroups: -1, BudgetUSD: -1, CallTimeout: -time.Second}
	assert.Len(t, bad.Validate(), 4)
}

func TestKnowledgeExtractionBudgets_DefaultsOverrideAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ctxt.yaml")
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o644))
	cfg, err := Load("ctxt", path)
	require.NoError(t, err)
	assert.Equal(t, DefaultEntityMaxWindows, cfg.Knowledge.Entities.MaxWindows)
	assert.Equal(t, 12, cfg.Knowledge.Entities.MaxWindows)
	assert.Equal(t, DefaultClaimLongMaxWindows, cfg.Knowledge.Claims.LongMaxWindows)
	assert.Equal(t, 60, cfg.Knowledge.Claims.LongMaxWindows)
	assert.Equal(t, DefaultClaimLongMaxClaims, cfg.Knowledge.Claims.LongMaxClaims)
	assert.Equal(t, 160, cfg.Knowledge.Claims.LongMaxClaims)
	assert.Empty(t, Validate(cfg))

	require.NoError(t, os.WriteFile(path, []byte(`knowledge:
  entities:
    max_windows: 20
  claims:
    long_max_windows: 80
    long_max_claims: 240
`), 0o644))
	cfg, err = Load("ctxt", path)
	require.NoError(t, err)
	assert.Equal(t, 20, cfg.Knowledge.Entities.MaxWindows)
	assert.Equal(t, 80, cfg.Knowledge.Claims.LongMaxWindows)
	assert.Equal(t, 240, cfg.Knowledge.Claims.LongMaxClaims)
	assert.Empty(t, Validate(cfg))

	// Zero values mean defaults and pass validation.
	assert.Empty(t, KnowledgeConfig{}.Validate())

	// Negative values fail validation with the exact field paths.
	badCfg := &Config{
		Knowledge: KnowledgeConfig{
			Entities: KnowledgeEntitiesConfig{MaxWindows: -1},
			Claims: KnowledgeClaimsConfig{
				LongMaxWindows: -2,
				LongMaxClaims:  -3,
			},
		},
	}
	errs := Validate(badCfg)
	fields := make([]string, 0, len(errs))
	for _, e := range errs {
		fields = append(fields, e.Field)
	}
	assert.Contains(t, fields, "knowledge.entities.max_windows")
	assert.Contains(t, fields, "knowledge.claims.long_max_windows")
	assert.Contains(t, fields, "knowledge.claims.long_max_claims")
}
