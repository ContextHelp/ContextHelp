package config

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

func loadWithYAML(t *testing.T, body string) (*Config, error) {
	t.Helper()
	home := hermeticHome(t)
	withChdir(t, home)
	writeYAML(t, filepath.Join(home, ".config", "contexthelp", "ctxt.yaml"), body)
	return Load("ctxt", "")
}

func TestLoad_LanguageDefaultsToEn(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	cfg, err := Load("ctxt", "")
	require.NoError(t, err)
	assert.Equal(t, "en", cfg.Language)
	assert.Empty(t, cfg.I18n.Languages)
	assert.False(t, cfg.I18n.Translate)
	assert.False(t, cfg.I18n.Tags)
	got, err := cfg.ResolveLanguage("")
	require.NoError(t, err)
	assert.Equal(t, "en", got)
}

func TestLoad_LanguageFromFileEnvAndOverride(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	writeYAML(t, filepath.Join(home, ".config", "contexthelp", "ctxt.yaml"), "language: fr\n")

	cfg, err := Load("ctxt", "")
	require.NoError(t, err)
	assert.Equal(t, "fr", cfg.Language, "file")

	t.Setenv("CTXT_LANGUAGE", "de")
	cfg, err = Load("ctxt", "")
	require.NoError(t, err)
	assert.Equal(t, "de", cfg.Language, "env beats file")

	cfg, err = LoadWithOverrides("ctxt", "", nil, map[string]any{"language": "es"})
	require.NoError(t, err)
	assert.Equal(t, "es", cfg.Language, "-c key=value beats env")
}

func TestLoad_LanguageInvalidFailsListingCodes(t *testing.T) {
	_, err := loadWithYAML(t, "language: klingon\n")
	require.Error(t, err)
	var ue *doclang.UnsupportedLanguageError
	require.True(t, errors.As(err, &ue), "typed so the CLI maps it to exit 2")
	assert.Contains(t, err.Error(), "language")
	for _, c := range doclang.Codes() {
		assert.Contains(t, err.Error(), c)
	}
}

func TestLoad_LanguageEnvInvalidFails(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	t.Setenv("CTXT_LANGUAGE", "xx")
	_, err := Load("ctxt", "")
	require.Error(t, err)
}

func TestLoad_I18nLanguages(t *testing.T) {
	cfg, err := loadWithYAML(t, "language: fr\ni18n:\n  languages: [en, ar]\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"en", "ar"}, cfg.I18n.Languages)
}

func TestLoad_I18nLanguagesInvalidCodeIsTyped(t *testing.T) {
	_, err := loadWithYAML(t, "i18n:\n  languages: [fr, xx]\n")
	require.Error(t, err)
	var ue *doclang.UnsupportedLanguageError
	require.True(t, errors.As(err, &ue))
	assert.Contains(t, err.Error(), "i18n.languages[1]")
}

func TestLoad_I18nLanguagesRejectMainAndDuplicates(t *testing.T) {
	_, err := loadWithYAML(t, "language: fr\ni18n:\n  languages: [en, fr]\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "main language")

	_, err = loadWithYAML(t, "i18n:\n  languages: [fr]\n")
	require.NoError(t, err, "default main language en is not fr")

	_, err = loadWithYAML(t, "i18n:\n  languages: [en]\n")
	require.Error(t, err, "unset language is en: listing en is the main language")

	_, err = loadWithYAML(t, "i18n:\n  languages: [fr, fr]\n")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate")
}

func TestLoad_RemovedI18nKeysNameReplacement(t *testing.T) {
	cases := map[string]string{
		"i18n:\n  main_language: fr\n":         "language",
		"i18n:\n  enabled: false\n":            "i18n.enabled",
		"i18n:\n  preferred_languages: [fr]\n": "i18n.languages",
		"i18n:\n  auto_translate: false\n":     "i18n.translate",
		"i18n:\n  translate_tags: false\n":     "i18n.tags",
	}
	for body, replacement := range cases {
		_, err := loadWithYAML(t, body)
		require.Error(t, err, body)
		assert.Contains(t, err.Error(), "no longer supported", body)
		assert.Contains(t, err.Error(), replacement, body)
	}
}

func TestValidate_Language(t *testing.T) {
	cfg := &Config{Language: "fr"}
	for _, e := range Validate(cfg) {
		assert.NotEqual(t, "language", e.Field)
	}
	cfg.Language = "xx"
	var found bool
	for _, e := range Validate(cfg) {
		if e.Field == "language" {
			found = true
			assert.Contains(t, e.Message, "en fr es de it ar pt")
		}
	}
	assert.True(t, found, "config validate reports it")
}

func TestValidate_I18n(t *testing.T) {
	fields := func(cfg *Config) map[string]string {
		m := map[string]string{}
		for _, e := range Validate(cfg) {
			m[e.Field] = e.Message
		}
		return m
	}
	cfg := &Config{Language: "fr", I18n: I18nConfig{Languages: []string{"en", "ar"}}}
	got := fields(cfg)
	assert.NotContains(t, got, "i18n.languages[0]")
	assert.NotContains(t, got, "i18n.languages[1]")

	cfg.I18n.Languages = []string{"xx", "fr", "ar", "ar"}
	got = fields(cfg)
	assert.Contains(t, got["i18n.languages[0]"], "unsupported")
	assert.Contains(t, got["i18n.languages[1]"], "main language")
	assert.Contains(t, got["i18n.languages[3]"], "duplicate")

	yes := true
	cfg = &Config{I18n: I18nConfig{MainLanguage: "fr", Enabled: &yes, PreferredLanguages: []string{"fr"}, AutoTranslate: &yes, TranslateTags: &yes}}
	got = fields(cfg)
	assert.Contains(t, got["i18n.main_language"], "language")
	assert.Contains(t, got["i18n.enabled"], "no longer supported")
	assert.Contains(t, got["i18n.preferred_languages"], "i18n.languages")
	assert.Contains(t, got["i18n.auto_translate"], "i18n.translate")
	assert.Contains(t, got["i18n.translate_tags"], "i18n.tags")
}

func TestConfigResolveLanguage_RequestBeatsConfig(t *testing.T) {
	c := &Config{Language: "fr"}
	got, err := c.ResolveLanguage("de")
	require.NoError(t, err)
	assert.Equal(t, "de", got)
	got, err = c.ResolveLanguage("")
	require.NoError(t, err)
	assert.Equal(t, "fr", got)
	_, err = c.ResolveLanguage("xx")
	require.Error(t, err)
	got, err = (&Config{}).ResolveLanguage("")
	require.NoError(t, err)
	assert.Equal(t, "en", got)
}
