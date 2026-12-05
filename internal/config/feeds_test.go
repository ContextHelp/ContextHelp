package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFeedsConfigDefaultsAndYAML(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)

	cfg, err := LoadWithOverrides("dpkms", "", nil, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(524288000), cfg.Feeds.EnclosureMaxBytes)
	assert.Equal(t, int64(524288000), cfg.Feeds.EffectiveEnclosureMaxBytes())

	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte("feeds:\n  enclosure_max_bytes: 10485760\n"), 0o600))
	cfg2, err := LoadWithOverrides("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	assert.Equal(t, int64(10485760), cfg2.Feeds.EnclosureMaxBytes)
	assert.Equal(t, int64(10485760), cfg2.Feeds.EffectiveEnclosureMaxBytes())

	unknown, err := UnknownKeys(path)
	require.NoError(t, err)
	assert.Empty(t, unknown)
}

func TestValidateFeedsEnclosureMaxBytes(t *testing.T) {
	var zero FeedsConfig
	assert.Equal(t, DefaultFeedsEnclosureMaxBytes, zero.EffectiveEnclosureMaxBytes())

	cfg := &Config{Feeds: FeedsConfig{EnclosureMaxBytes: -1}}
	errs := Validate(cfg)
	found := false
	for _, e := range errs {
		if e.Field == "feeds.enclosure_max_bytes" {
			found = true
			break
		}
	}
	assert.True(t, found, "expected validation error on feeds.enclosure_max_bytes, got %v", errs)

	cfg.Feeds.EnclosureMaxBytes = 0
	for _, e := range Validate(cfg) {
		assert.NotEqual(t, "feeds.enclosure_max_bytes", e.Field)
	}
}
