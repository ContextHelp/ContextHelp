package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadDpkmsYAML(t *testing.T, body string) (*Config, error) {
	t.Helper()
	home := hermeticHome(t)
	withChdir(t, home)
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return LoadWithOverrides("dpkms", "", []string{path}, nil)
}

// providers.<role>.timeout and a per-pipeline override of it load as
// durations; unset stays 0 (the default applies at call time).
func TestLoad_ProviderTimeouts(t *testing.T) {
	cfg, err := loadDpkmsYAML(t, `providers:
  llm:
    timeout: 45m
  vision:
    timeout: 20m
  summarization:
    timeout: 1h30m
pipelines:
  overrides:
    text.short:
      providers:
        llm:
          timeout: 2h
`)
	require.NoError(t, err)
	assert.Equal(t, 45*time.Minute, cfg.Providers.LLM.Timeout)
	assert.Equal(t, 20*time.Minute, cfg.Providers.Vision.Timeout)
	assert.Equal(t, 90*time.Minute, cfg.Providers.Summarization.Timeout)
	assert.Equal(t, 2*time.Hour, cfg.Pipelines.Overrides["text.short"].Providers["llm"].Timeout)
	assert.Empty(t, providerErrs(cfg))

	unset, err := loadDpkmsYAML(t, "providers:\n  llm:\n    backend: auto\n")
	require.NoError(t, err)
	assert.Zero(t, unset.Providers.LLM.Timeout)
}

// A timeout that is not a duration stops the load.
func TestLoad_ProviderTimeoutUnparsable(t *testing.T) {
	_, err := loadDpkmsYAML(t, "providers:\n  llm:\n    timeout: soon\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "soon")
}

func TestValidate_ProviderTimeouts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		set   func(*Config)
		field string
		msg   string
	}{
		{"negative", func(c *Config) { c.Providers.LLM.Timeout = -time.Second }, "providers.llm.timeout", "at least 1s"},
		{"bare number is nanoseconds", func(c *Config) { c.Providers.Vision.Timeout = 600 }, "providers.vision.timeout", "at least 1s"},
		{"past the cap", func(c *Config) { c.Providers.Summarization.Timeout = 3 * time.Hour }, "providers.summarization.timeout", "at most 2h0m0s"},
		{"role without calls", func(c *Config) { c.Providers.OCR.Timeout = time.Minute }, "providers.ocr.timeout", "remove it"},
		{"override past the cap", func(c *Config) {
			c.Pipelines.Overrides = map[string]PipelineOverride{"text.short": {Providers: map[string]ProviderBackendConfig{"llm": {Timeout: 5 * time.Hour}}}}
		}, "pipelines.overrides.text.short.providers.llm.timeout", "at most"},
		{"override on frames", func(c *Config) {
			c.Pipelines.Overrides = map[string]PipelineOverride{"video.generic": {Providers: map[string]ProviderBackendConfig{"frames": {Timeout: time.Minute}}}}
		}, "pipelines.overrides.video.generic.providers.frames.timeout", "remove it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{}
			tc.set(c)
			errs := providerErrs(c)
			require.Len(t, errs, 1, "%v", errs)
			assert.Equal(t, tc.field, errs[0].Field)
			assert.Contains(t, errs[0].Message, tc.msg)
		})
	}
	t.Run("bounds are valid", func(t *testing.T) {
		c := &Config{}
		c.Providers.LLM.Timeout = MaxLLMCallTimeout
		c.Providers.Vision.Timeout = MinLLMCallTimeout
		assert.Empty(t, providerErrs(c))
	})
}

// A per-pipeline override's timeout wins; an override without one
// inherits the role's.
func TestOverlay_Timeout(t *testing.T) {
	base := ProviderBackendConfig{Backend: "ollama", Timeout: 30 * time.Minute}
	assert.Equal(t, time.Hour, base.Overlay(ProviderBackendConfig{Timeout: time.Hour}).Timeout)
	assert.Equal(t, 30*time.Minute, base.Overlay(ProviderBackendConfig{Model: "m"}).Timeout)
	assert.Equal(t, 30*time.Minute, base.Overlay(ProviderBackendConfig{Backend: "openai"}).Timeout, "a timeout is not the backend's: it crosses the hosted line")
}
