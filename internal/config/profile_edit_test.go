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

	require.NoError(t, CreateProfile(path, "growth"))
	got := readLayer(t, path)
	assert.Contains(t, got, "# instance")
	assert.Contains(t, got, "access: private")
	assert.Contains(t, got, "description: Ops")
	assert.Contains(t, got, "growth:\n      description: Profile for growth")

	err := CreateProfile(path, "ops")
	require.ErrorIs(t, err, ErrProfileExists)
	assert.Equal(t, got, readLayer(t, path), "a refused create writes nothing")
}

// A missing file is created holding only the new profile.
func TestCreateProfileMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	require.NoError(t, CreateProfile(path, "growth"))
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
