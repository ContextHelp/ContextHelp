package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeLayer writes body as a config file and returns its path.
func writeLayer(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func readLayer(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(raw)
}

// CreateProfile adds a profile with a placeholder description, keeping
// the rest of the file; a name the file already defines is refused and
// nothing is written.
func TestCreateProfile(t *testing.T) {
	path := writeLayer(t, "# instance\nserver:\n  access: private\nprofile:\n  profiles:\n    ops:\n      description: Ops\n")

	require.NoError(t, CreateProfile(path, "growth", PlaceholderProfile("growth")))
	got := readLayer(t, path)
	assert.Contains(t, got, "# instance")
	assert.Contains(t, got, "access: private")
	assert.Contains(t, got, "description: Ops")
	assert.Contains(t, got, "growth:\n      description: Profile for growth")

	err := CreateProfile(path, "ops", PlaceholderProfile("ops"))
	require.ErrorIs(t, err, ErrProfileExists)
	assert.Equal(t, got, readLayer(t, path), "a refused create writes nothing")
}

// A missing file is created holding only the new profile.
func TestCreateProfileMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, CreateProfile(path, "growth", PlaceholderProfile("growth")))
	assert.Equal(t, "profile:\n  profiles:\n    growth:\n      description: Profile for growth\n", readLayer(t, path))
}

// RemoveProfile deletes the profile and clears profile.default when it
// pointed there; other profiles and the default pointer elsewhere stay.
func TestRemoveProfile(t *testing.T) {
	path := writeLayer(t, "profile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n    growth:\n      description: Growth\n")

	require.NoError(t, RemoveProfile(path, "growth"))
	got := readLayer(t, path)
	assert.NotContains(t, got, "growth")
	assert.Contains(t, got, "default: ops")

	require.NoError(t, RemoveProfile(path, "ops"))
	got = readLayer(t, path)
	assert.NotContains(t, got, "ops")
	assert.Contains(t, got, `default: ""`)

	err := RemoveProfile(path, "ops")
	require.ErrorIs(t, err, ErrProfileNotInLayer)
}

// EditProfileSchema writes only the version and the fields mutate
// names, bumping the version; a profile the file does not define is
// refused and nothing is written.
func TestEditProfileSchema(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n      schema:\n        version: 4\n        topic_vocabulary: [security]\n")

	v, err := EditProfileSchema(path, "ops", func(s *ProfileSchema) ([]string, error) {
		s.EntityTypes = append(s.EntityTypes, "decision")
		s.TopicVocabulary = nil // not named: must not be written
		return []string{"entity_types"}, nil
	})
	require.NoError(t, err)
	assert.Equal(t, 5, v)
	got := readLayer(t, path)
	assert.Contains(t, got, "version: 5")
	assert.Contains(t, got, "- decision")
	assert.Contains(t, got, "topic_vocabulary: [security]", "an unnamed field keeps its text")
	assert.NotContains(t, got, "classification_rules")

	before := got
	_, err = EditProfileSchema(path, "elsewhere", func(*ProfileSchema) ([]string, error) { return nil, nil })
	require.ErrorIs(t, err, ErrProfileNotInLayer)
	assert.Equal(t, before, readLayer(t, path))
}

// A mutate error is returned and nothing is written.
func TestEditProfileSchemaMutateError(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops: {}\n")
	before := readLayer(t, path)
	_, err := EditProfileSchema(path, "ops", func(*ProfileSchema) ([]string, error) {
		return nil, assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)
	assert.Equal(t, before, readLayer(t, path))
}

// CreateProfile writes a full definition: every field the definition
// sets, and no key for a field it leaves empty.
func TestCreateProfileFullDefinition(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n")
	p := FocusProfile{
		Description:  "Ada — eng",
		Tags:         []string{"agent:ada", "dept:eng"},
		RerankBoosts: map[string]float64{"dept:eng": 0.1},
	}
	require.NoError(t, CreateProfile(path, "ada", p))

	cfg, err := LoadWithOverrides("dpkms", path, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, p, cfg.Profile.Profiles["ada"])
	assert.NotContains(t, readLayer(t, path), "mention_namespaces", "an empty field gains no key")
}

// ReplaceProfile replaces an existing entry whole and leaves every other
// profile and profile.default byte for byte.
func TestReplaceProfile(t *testing.T) {
	const body = "# instance\nprofile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n    ada:\n      description: Old\n      tags: [old]\n      mention_namespaces: [team]\n"
	path := writeLayer(t, body)
	p := FocusProfile{Description: "Ada — eng", Tags: []string{"agent:ada"}}

	require.NoError(t, ReplaceProfile(path, "ada", p))
	got := readLayer(t, path)
	assert.Contains(t, got, "# instance\nprofile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n", "the rest of the file is unchanged")
	cfg, err := LoadWithOverrides("dpkms", path, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, p, cfg.Profile.Profiles["ada"], "every field comes from the argument")
	assert.Equal(t, "ops", cfg.Profile.Default)
}

// An absent profile is ErrProfileNotFound and the file is unchanged.
func TestReplaceProfileAbsent(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n")
	before := readLayer(t, path)
	err := ReplaceProfile(path, "ada", FocusProfile{Description: "x"})
	require.ErrorIs(t, err, ErrProfileNotFound)
	assert.Equal(t, before, readLayer(t, path))
}

// A replacement that makes the section invalid (a second default) is
// refused and the file is unchanged.
func TestReplaceProfileInvalidSection(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n      default: true\n    ada:\n      description: Ada\n")
	before := readLayer(t, path)
	err := ReplaceProfile(path, "ada", FocusProfile{Description: "Ada", Default: true})
	var rule *ProfileRuleError
	require.ErrorAs(t, err, &rule)
	assert.Equal(t, ProfileRuleSeveralDefaults, rule.Rule)
	assert.Equal(t, before, readLayer(t, path))
}

// RemoveProfile removes a profile whose name the name rule rejects, so
// an instance config with one can be repaired.
func TestRemoveProfileInvalidName(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    Old.Name:\n      description: x\n    ops:\n      description: Ops\n")
	require.NoError(t, RemoveProfile(path, "Old.Name"))
	assert.NotContains(t, readLayer(t, path), "Old.Name")
}

// A profile created as the default becomes the file's profile.default,
// and no other profile in the file stays marked default: the section
// keeps one default.
func TestCreateProfileAsDefault(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n      default: true\n")

	require.NoError(t, CreateProfile(path, "growth", FocusProfile{Description: "Growth", Default: true}))
	got := readLayer(t, path)
	assert.NotContains(t, got, "default: true")
	cfg, err := LoadWithOverrides("dpkms", path, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "growth", cfg.Profile.Default)
	assert.Equal(t, "growth", cfg.Profile.EffectiveDefault())
	assert.Equal(t, FocusProfile{Description: "Growth"}, cfg.Profile.Profiles["growth"])
	assert.Equal(t, FocusProfile{Description: "Ops"}, cfg.Profile.Profiles["ops"])
}

// EditProfile writes only the fields mutate names: the rest of the
// entry (namespaces, schema), the other profiles and the file's
// comments stay as they were. An empty description or tag set removes
// the key.
func TestEditProfile(t *testing.T) {
	const body = "# instance\nprofile:\n  profiles:\n    ops:\n      description: Ops\n    ada:\n      description: Old\n      tags: [old]\n      mention_namespaces: [team]\n      schema:\n        version: 2\n"
	path := writeLayer(t, body)

	require.NoError(t, editProfile(path, "ada", func(p *FocusProfile) ([]string, error) {
		assert.Equal(t, "Old", p.Description)
		assert.Equal(t, []string{"old"}, p.Tags)
		p.Description = "Ada — eng"
		p.Tags = append(p.Tags, "new")
		return []string{"description", "tags"}, nil
	}))
	got := readLayer(t, path)
	assert.Contains(t, got, "# instance\nprofile:\n  profiles:\n    ops:\n      description: Ops\n")
	cfg, err := LoadWithOverrides("dpkms", path, nil, nil)
	require.NoError(t, err)
	ada := cfg.Profile.Profiles["ada"]
	assert.Equal(t, "Ada — eng", ada.Description)
	assert.Equal(t, []string{"old", "new"}, ada.Tags)
	assert.Equal(t, []string{"team"}, ada.MentionNamespaces)
	assert.Equal(t, 2, ada.Schema.Version)

	require.NoError(t, editProfile(path, "ada", func(p *FocusProfile) ([]string, error) {
		p.Description, p.Tags = "", nil
		return []string{"description", "tags"}, nil
	}))
	got = readLayer(t, path)
	assert.NotContains(t, got, "Ada — eng")
	assert.NotContains(t, got, "tags:")
	assert.Contains(t, got, "mention_namespaces")
}

// Marking a profile default points profile.default at it and unmarks
// every other profile; unmarking the default leaves the section with
// no default pointer. Unmarking a profile that is not the default
// changes nothing.
func TestEditProfileDefault(t *testing.T) {
	path := writeLayer(t, "profile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n    ada:\n      description: Ada\n    bob:\n      description: Bob\n")
	setDefault := func(name string, on bool) {
		t.Helper()
		require.NoError(t, editProfile(path, name, func(p *FocusProfile) ([]string, error) {
			p.Default = on
			return []string{"default"}, nil
		}))
	}
	load := func() ProfileConfig {
		t.Helper()
		cfg, err := LoadWithOverrides("dpkms", path, nil, nil)
		require.NoError(t, err)
		return cfg.Profile
	}

	setDefault("ada", true)
	assert.Equal(t, "ada", load().EffectiveDefault())

	before := readLayer(t, path)
	setDefault("bob", false)
	assert.Equal(t, before, readLayer(t, path), "unmarking a profile that is not the default writes nothing")

	setDefault("ada", false)
	assert.Equal(t, "", load().EffectiveDefault())
	assert.NotContains(t, readLayer(t, path), "default: ada")

	// The mutate func sees whether the profile is the file's default.
	require.NoError(t, editProfile(path, "ops", func(p *FocusProfile) ([]string, error) {
		assert.False(t, p.Default)
		return nil, nil
	}))
	setDefault("ops", true)
	require.NoError(t, editProfile(path, "ops", func(p *FocusProfile) ([]string, error) {
		assert.True(t, p.Default)
		return nil, nil
	}))
}

// An edit of a profile the file does not define, or a mutate error, is
// refused and nothing is written.
func TestEditProfileRefused(t *testing.T) {
	path := writeLayer(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n")
	before := readLayer(t, path)
	_, err := EditProfile(path, "ada", func(p *FocusProfile) ([]string, error) {
		p.Description = "x"
		return []string{"description"}, nil
	})
	require.ErrorIs(t, err, ErrProfileNotInLayer)

	boom := assert.AnError
	_, err = EditProfile(path, "ops", func(p *FocusProfile) ([]string, error) {
		p.Description = "x"
		return nil, boom
	})
	require.ErrorIs(t, err, boom)

	_, err = EditProfile(path, "ops", func(p *FocusProfile) ([]string, error) {
		return []string{"schema"}, nil
	})
	require.Error(t, err, "only description, tags and default are editable")
	assert.Equal(t, before, readLayer(t, path))
}

// editProfile is EditProfile for a test that does not read the changed
// fields.
func editProfile(path, name string, mutate func(p *FocusProfile) ([]string, error)) error {
	_, err := EditProfile(path, name, mutate)
	return err
}
