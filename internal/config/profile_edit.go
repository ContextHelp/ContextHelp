package config

import (
	"errors"
	"fmt"
	"regexp"
)

// The instance's profile definitions live in its own config file
// (ADR-077 §6); these edit them there, one file layer at a time, so the
// file gains only the keys an edit names (see Layer).

// ErrProfileExists is a create of a profile the file already defines.
var ErrProfileExists = errors.New("profile already exists")

// ErrProfileNotInLayer is an edit of a profile the file does not
// define: it is absent, or another config layer sets it.
var ErrProfileNotInLayer = errors.New("profile is not defined in this file")

// profileNameRe is the shape of a profile name: a slug. The config
// reader splits keys on "." and folds case, so a name outside it would
// not read back as written.
var profileNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidateProfileName reports whether name is a valid profile name:
// lowercase letters, digits, hyphens and underscores, starting with a
// letter or digit, at most 64 characters. Validate checks every
// profile.profiles key with it; the profile write commands refuse a
// name it rejects.
func ValidateProfileName(name string) error {
	if !profileNameRe.MatchString(name) {
		return fmt.Errorf("invalid profile name %q: use lowercase letters, digits, hyphens and underscores, starting with a letter or digit, at most 64 characters", name)
	}
	return nil
}

// CreateProfile adds profile name to the config file at path with a
// placeholder description. A missing file is created.
func CreateProfile(path, name string) error {
	return EditLayer(path, func(l *Layer) error {
		if l.Has("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileExists, name, l.Path())
		}
		return l.Set("Profile for "+name, "profile", "profiles", name, "description")
	})
}

// RemoveProfile deletes profile name from the config file at path and
// clears that file's profile.default when it named the profile.
func RemoveProfile(path, name string) error {
	return EditLayer(path, func(l *Layer) error {
		if !l.Delete("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileNotInLayer, name, l.Path())
		}
		var def string
		if _, err := l.Decode(&def, "profile", "default"); err != nil {
			return err
		}
		if def == name {
			return l.Set("", "profile", "default")
		}
		return nil
	})
}

// EditProfileSchema applies mutate to profile name's schema as the
// config file at path holds it, bumps the version, and writes back only
// the version and the schema fields mutate names (entity_types,
// topic_vocabulary, classification_rules). It returns the new version.
// On any error nothing is written.
func EditProfileSchema(path, name string, mutate func(s *ProfileSchema) (fields []string, err error)) (int, error) {
	var version int
	err := EditLayer(path, func(l *Layer) error {
		if !l.Has("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileNotInLayer, name, l.Path())
		}
		key := func(field ...string) []string {
			return append([]string{"profile", "profiles", name, "schema"}, field...)
		}
		var s ProfileSchema
		if _, err := l.Decode(&s, key()...); err != nil {
			return err
		}
		fields, err := mutate(&s)
		if err != nil {
			return err
		}
		s.Version++
		values := map[string]any{
			"entity_types":         s.EntityTypes,
			"topic_vocabulary":     s.TopicVocabulary,
			"classification_rules": s.ClassificationRules,
		}
		for _, f := range fields {
			v, ok := values[f]
			if !ok {
				return fmt.Errorf("config: profile schema has no field %q", f)
			}
			if err := l.Set(v, key(f)...); err != nil {
				return err
			}
		}
		version = s.Version
		return l.Set(s.Version, key("version")...)
	})
	if err != nil {
		return 0, err
	}
	return version, nil
}
