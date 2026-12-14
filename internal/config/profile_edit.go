package config

import (
	"errors"
	"fmt"
	"regexp"

	"gopkg.in/yaml.v3"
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

// ErrProfileNotFound is an edit of a profile the file does not define.
var ErrProfileNotFound = errors.New("profile not found")

// PlaceholderProfile is the definition `dpkms profile create` writes: a
// placeholder description.
func PlaceholderProfile(name string) FocusProfile {
	return FocusProfile{Description: "Profile for " + name}
}

// CreateProfile adds profile name, defined as p, to the config file at
// path. Only the fields p sets are written. A missing file is created.
// Refused, nothing written, when the file already defines name or the
// file's profile section would break a profile rule (ValidateProfiles).
func CreateProfile(path, name string, p FocusProfile) error {
	return EditLayer(path, func(l *Layer) error {
		if l.Has("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileExists, name, l.Path())
		}
		return setProfile(l, name, p)
	})
}

// ReplaceProfile replaces the definition of profile name in the config
// file at path with p, whole: a field p leaves empty is removed.
// profile.default and every other profile are left alone. Refused,
// nothing written, when the file does not define name
// (ErrProfileNotFound) or the file's profile section would break a
// profile rule (ValidateProfiles).
func ReplaceProfile(path, name string, p FocusProfile) error {
	return EditLayer(path, func(l *Layer) error {
		if !l.Has("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileNotFound, name, l.Path())
		}
		return setProfile(l, name, p)
	})
}

// setProfile writes p as profile name's whole entry, then checks the
// file's resulting profile section.
func setProfile(l *Layer, name string, p FocusProfile) error {
	entry, err := profileEntry(p)
	if err != nil {
		return err
	}
	if err := l.Set(entry, "profile", "profiles", name); err != nil {
		return err
	}
	var section ProfileConfig
	if _, err := l.Decode(&section, "profile"); err != nil {
		return err
	}
	return ValidateProfiles(section)
}

// profileEntry is p as a mapping of the fields it sets: a field left at
// its zero value gains no key in the file.
func profileEntry(p FocusProfile) (map[string]any, error) {
	raw, err := yaml.Marshal(p)
	if err != nil {
		return nil, fmt.Errorf("config: encode profile: %w", err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("config: encode profile: %w", err)
	}
	for k, v := range m {
		if isZeroEntry(v) {
			delete(m, k)
		}
	}
	return m, nil
}

// isZeroEntry reports whether a decoded yaml value carries nothing: nil,
// a zero scalar, an empty collection, or a mapping of zero values.
func isZeroEntry(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case int:
		return x == 0
	case float64:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		for _, e := range x {
			if !isZeroEntry(e) {
				return false
			}
		}
		return true
	}
	return false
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
