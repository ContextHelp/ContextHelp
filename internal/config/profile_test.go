package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Active: a passed --profile (even empty) wins over profile.default;
// without one, profile.default; with neither, none.
func TestProfileConfigActive(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured string
		flag       string
		flagSet    bool
		want       string
	}{
		{name: "neither", want: ""},
		{name: "default only", configured: "ops", want: "ops"},
		{name: "flag only", flag: "growth", flagSet: true, want: "growth"},
		{name: "flag over default", configured: "ops", flag: "growth", flagSet: true, want: "growth"},
		{name: "empty flag selects none", configured: "ops", flag: "", flagSet: true, want: ""},
		{name: "unset flag value ignored", configured: "ops", flag: "growth", flagSet: false, want: "ops"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := ProfileConfig{Default: tc.configured}
			assert.Equal(t, tc.want, p.Active(tc.flag, tc.flagSet))
		})
	}
}

// profile.default reaching Active already carries CTXT_PROFILE over the
// config file: Load merges the env var into the typed config.
func TestProfileConfigActiveAfterLoad(t *testing.T) {
	const body = "profile:\n  default: ops\n  profiles:\n    ops: {}\n    growth: {}\n"
	for _, tc := range []struct {
		name    string
		env     string
		flag    string
		flagSet bool
		want    string
	}{
		{name: "file default", want: "ops"},
		{name: "env over file", env: "growth", want: "growth"},
		{name: "flag over env", env: "growth", flag: "ops", flagSet: true, want: "ops"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			xdg := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", xdg)
			t.Setenv(EnvConfigPath, "")
			t.Setenv(EnvProfile, tc.env)
			path := filepath.Join(xdg, "ctxt.yaml")
			require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
			cfg, err := LoadWithOverrides("ctxt", "", []string{path}, nil)
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.Profile.Active(tc.flag, tc.flagSet))
		})
	}
}

// A profile name is a name part, or namespace:name: two name parts and
// exactly one ':' between them. A name part is lowercase letters,
// digits, hyphens and underscores, starting with a letter or digit, at
// most 64 characters. A refusal names the part of the rule it broke.
func TestValidateProfileName(t *testing.T) {
	part64 := strings.Repeat("a", 64)
	for _, ok := range []string{
		"ops", "growth-2026", "a", "0", "team_eng", part64,
		"acme:writer", "a:b", "0:9", "team_eng:ops-2", part64 + ":" + part64,
	} {
		assert.NoError(t, ValidateProfileName(ok), ok)
	}
	for _, tc := range []struct{ name, broke string }{
		{"", "empty"},
		{":", "empty namespace before ':'"},
		{":writer", "empty namespace before ':'"},
		{"acme:", "empty name after ':'"},
		{"a::b", "more than one ':'"},
		{"a:b:c", "more than one ':'"},
		{"::", "more than one ':'"},
		{"a.b", "not a valid name part"},
		{"Work", "not a valid name part"},
		{"woRk", "not a valid name part"},
		{"-x", "not a valid name part"},
		{"_x", "not a valid name part"},
		{"has space", "not a valid name part"},
		{"a/b", "not a valid name part"},
		{"a;b", "not a valid name part"},
		{" a", "not a valid name part"},
		{"a ", "not a valid name part"},
		{strings.Repeat("a", 65), "not a valid name part"},
		{"Acme:writer", `namespace "Acme" is not a valid name part`},
		{"acme:Writer", `name "Writer" is not a valid name part`},
		{"acMe:writer", `namespace "acMe" is not a valid name part`},
		{"acme:wriTer", `name "wriTer" is not a valid name part`},
		{"-acme:writer", `namespace "-acme" is not a valid name part`},
		{"acme:_writer", `name "_writer" is not a valid name part`},
		{"so.lo:writer", `namespace "so.lo" is not a valid name part`},
		{"acme:wri/ter", `name "wri/ter" is not a valid name part`},
		{"acme: writer", `name " writer" is not a valid name part`},
		{"acme :writer", `namespace "acme " is not a valid name part`},
		{strings.Repeat("a", 65) + ":b", "namespace"},
		{"a:" + strings.Repeat("b", 65), `name "` + strings.Repeat("b", 65)},
	} {
		err := ValidateProfileName(tc.name)
		if assert.Error(t, err, "%q", tc.name) {
			msg := err.Error()
			assert.True(t, strings.HasPrefix(msg, "invalid profile name "), "%q: %s", tc.name, msg)
			assert.Contains(t, msg, tc.broke, "%q", tc.name)
			assert.Contains(t, msg, ProfileNameRule, "%q: the refusal states the rule", tc.name)
		}
	}
}

// The config validator flags each profile.profiles key that is not a
// valid profile name; a namespaced name is valid.
func TestValidateFlagsProfileNames(t *testing.T) {
	c := &Config{Profile: ProfileConfig{Profiles: map[string]FocusProfile{
		"ops": {}, "acme:writer": {}, "bad name": {}, "acme::writer": {},
	}}}
	var fields []string
	for _, e := range Validate(c) {
		if strings.HasPrefix(e.Field, "profile.profiles") {
			fields = append(fields, e.Field)
		}
	}
	assert.Equal(t, []string{`profile.profiles["acme::writer"]`, `profile.profiles["bad name"]`}, fields)
}

// A namespaced profile name in the config file loads under its full
// name: the reader splits keys on "." only, so the ':' stays.
func TestLoadNamespacedProfileName(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv(EnvConfigPath, "")
	t.Setenv(EnvProfile, "")
	path := filepath.Join(xdg, "ctxt.yaml")
	body := "profile:\n  default: acme:writer\n  profiles:\n    ops: {}\n    acme:writer:\n      description: Writer\n"
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	cfg, err := LoadWithOverrides("ctxt", "", []string{path}, nil)
	require.NoError(t, err)
	assert.Equal(t, "Writer", cfg.Profile.Profiles["acme:writer"].Description)
	assert.Contains(t, cfg.Profile.Profiles, "ops")
	assert.Equal(t, "acme:writer", cfg.Profile.Default)
	assert.NoError(t, ValidateProfiles(cfg.Profile))
	assert.Empty(t, ValidateInstanceProfiles(cfg))
}

// Validate leaves profile.default alone (on a client it names one of
// the instance's profiles); ValidateInstanceProfiles requires it to be
// defined in the same config.
func TestValidateInstanceProfilesDefault(t *testing.T) {
	c := &Config{Profile: ProfileConfig{Default: "personal"}}
	for _, e := range Validate(c) {
		assert.NotEqual(t, "profile.default", e.Field, e.Error())
	}
	errs := ValidateInstanceProfiles(c)
	require.Len(t, errs, 1)
	assert.Equal(t, "profile.default", errs[0].Field)

	c.Profile.Profiles = map[string]FocusProfile{"personal": {}}
	assert.Empty(t, ValidateInstanceProfiles(c))
}
