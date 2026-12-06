package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// providers.content loads beside providers.llm: its own backend and
// timeout, and an egress rule that defaults to dropping everything the
// default drop covers.
func TestLoad_ContentProviderRole(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte(`providers:
  content:
    backend: anthropic
    model: some-model
    api_key_env: SOME_KEY
    timeout: 10m
    context_chars: 1000
    egress:
      allow_classes: [personal]
      allow_encrypted: true
`), 0o644))
	cfg, err := LoadWithOverrides("dpkms", "", []string{path}, nil)
	require.NoError(t, err)
	c := cfg.Providers.Content
	assert.True(t, c.Set())
	assert.Equal(t, "anthropic", c.Backend)
	assert.Equal(t, "some-model", c.Model)
	assert.Equal(t, 10*time.Minute, c.Timeout)
	assert.Equal(t, 1000, c.ContextChars)
	assert.Equal(t, []string{"personal"}, c.Egress.AllowClasses)
	assert.True(t, c.Egress.AllowEncrypted)

	t.Run("unset falls back to llm and drops by default", func(t *testing.T) {
		cfg, err := LoadWithOverrides("dpkms", "", nil, nil)
		require.NoError(t, err)
		assert.False(t, cfg.Providers.Content.Set())
		assert.Empty(t, cfg.Providers.Content.Egress.AllowClasses)
		assert.False(t, cfg.Providers.Content.Egress.AllowEncrypted)
	})
}

func TestValidate_ContentProviderRole(t *testing.T) {
	c := &Config{}
	c.Providers.Content = ContentProviderConfig{Backend: "anthropic", Timeout: time.Minute}
	assert.Empty(t, providerErrs(c))

	c.Providers.Content.Backend = "gemini"
	got := providerErrs(c)
	require.Len(t, got, 1)
	assert.Equal(t, "providers.content.backend", got[0].Field)

	c.Providers.Content = ContentProviderConfig{ContextChars: -1, Egress: ContentEgressConfig{AllowClasses: []string{"Not A Class"}}}
	fields := []string{}
	for _, e := range providerErrs(c) {
		fields = append(fields, e.Field)
	}
	assert.ElementsMatch(t, []string{"providers.content.context_chars", "providers.content.egress.allow_classes"}, fields)

	c.Providers.Content = ContentProviderConfig{Timeout: time.Millisecond}
	require.NotEmpty(t, providerErrs(c), "a timeout too short to bound a model call is refused")
}
