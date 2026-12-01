package config

import (
	"os"
	"path/filepath"
	"testing"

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
