package config

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

func TestLoad_MainLanguageDefaultsToEn(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	cfg, err := Load("ctxt", "")
	require.NoError(t, err)
	assert.Equal(t, "en", cfg.I18n.MainLanguage)
	got, err := cfg.I18n.ResolveLanguage("")
	require.NoError(t, err)
	assert.Equal(t, "en", got)
}

func TestLoad_MainLanguageFromFileEnvAndOverride(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	writeYAML(t, filepath.Join(home, ".config", "contexthelp", "ctxt.yaml"), "i18n:\n  main_language: fr\n")

	cfg, err := Load("ctxt", "")
	require.NoError(t, err)
	assert.Equal(t, "fr", cfg.I18n.MainLanguage, "file")

	t.Setenv("CTXT_I18N_MAIN_LANGUAGE", "de")
	cfg, err = Load("ctxt", "")
	require.NoError(t, err)
	assert.Equal(t, "de", cfg.I18n.MainLanguage, "env beats file")

	cfg, err = LoadWithOverrides("ctxt", "", nil, map[string]any{
		"i18n": map[string]any{"main_language": "es"},
	})
	require.NoError(t, err)
	assert.Equal(t, "es", cfg.I18n.MainLanguage, "-c key=value beats env")
}

func TestLoad_MainLanguageInvalidFailsListingCodes(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	writeYAML(t, filepath.Join(home, ".config", "contexthelp", "ctxt.yaml"), "i18n:\n  main_language: klingon\n")

	_, err := Load("ctxt", "")
	require.Error(t, err)
	var ue *doclang.UnsupportedLanguageError
	require.True(t, errors.As(err, &ue), "typed so the CLI maps it to exit 2")
	assert.Contains(t, err.Error(), "i18n.main_language")
	for _, c := range doclang.Codes() {
		assert.Contains(t, err.Error(), c)
	}
}

func TestLoad_MainLanguageEnvInvalidFails(t *testing.T) {
	home := hermeticHome(t)
	withChdir(t, home)
	t.Setenv("CTXT_I18N_MAIN_LANGUAGE", "xx")
	_, err := Load("ctxt", "")
	require.Error(t, err)
}

func TestValidate_MainLanguage(t *testing.T) {
	cfg := &Config{}
	cfg.I18n.MainLanguage = "fr"
	for _, e := range Validate(cfg) {
		assert.NotEqual(t, "i18n.main_language", e.Field)
	}
	cfg.I18n.MainLanguage = "xx"
	var found bool
	for _, e := range Validate(cfg) {
		if e.Field == "i18n.main_language" {
			found = true
			assert.Contains(t, e.Message, "en fr es de it ar pt")
		}
	}
	assert.True(t, found, "config validate reports it")
}

func TestI18nResolveLanguage_RequestBeatsConfig(t *testing.T) {
	c := I18nConfig{MainLanguage: "fr"}
	got, err := c.ResolveLanguage("de")
	require.NoError(t, err)
	assert.Equal(t, "de", got)
	got, err = c.ResolveLanguage("")
	require.NoError(t, err)
	assert.Equal(t, "fr", got)
	_, err = c.ResolveLanguage("xx")
	require.Error(t, err)
	// zero value (config built without Load) still resolves to en
	got, err = I18nConfig{}.ResolveLanguage("")
	require.NoError(t, err)
	assert.Equal(t, "en", got)
}
