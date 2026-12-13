package config

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitconfig "hop.top/kit/go/core/config"
)

// providers.suggest.allow_hosted defaults to false and loads from the
// file and from -c.
func TestSuggestAllowHostedLoad(t *testing.T) {
	cfg, err := loadFromYAML(t, "storage:\n  type: sqlite\n")
	require.NoError(t, err)
	assert.False(t, cfg.Providers.Suggest.AllowHosted)

	cfg, err = loadFromYAML(t, "providers:\n  suggest:\n    allow_hosted: true\n")
	require.NoError(t, err)
	assert.True(t, cfg.Providers.Suggest.AllowHosted)

	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "none.yaml"))
	_, overrides, err := kitconfig.ParseConfigArgs([]string{"providers.suggest.allow_hosted=true"})
	require.NoError(t, err)
	cfg, err = LoadWithOverrides("ctxt", "", nil, overrides)
	require.NoError(t, err)
	assert.True(t, cfg.Providers.Suggest.AllowHosted)
}
