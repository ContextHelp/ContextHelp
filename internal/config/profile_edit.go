package config

import (
	"errors"
	"fmt"
	"slices"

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

// ErrProfileNotFound is an edit of a profile the file does not define.
var ErrProfileNotFound = errors.New("profile not found")

// PlaceholderProfile is the definition `dpkms profile create` writes: a
// placeholder description.
func PlaceholderProfile(name string) FocusProfile {
	return FocusProfile{Description: "Profile for " + name}
}

// CreateProfile adds profile name, defined as p, to the config file at
// path. Only the fields p sets are written. A missing file is created.
// A p marked Default becomes the file's profile.default (setDefault).
// Refused, nothing written, when the file already defines name or the
// file's profile section would break a profile rule (ValidateProfiles).
// The file alone is checked: see Cascade.CreateProfile.
func CreateProfile(path, name string, p FocusProfile) error {
	return (*Cascade)(nil).CreateProfile(path, name, p)
}

// CreateProfile is CreateProfile checked against the whole cascade: also
// refused (ErrCascadeOverrules) when, with the new file, the merged
// config would break a profile rule or, for a p marked Default, would
// not make name the instance default.
func (c *Cascade) CreateProfile(path, name string, p FocusProfile) error {
	return EditLayer(path, func(l *Layer) error {
		if l.Has("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileExists, name, l.Path())
		}
		isDefault := p.Default
		p.Default = false
		if err := setProfile(l, name, p); err != nil {
			return err
		}
		var want *bool
		if isDefault {
			if err := setDefault(l, name, true); err != nil {
				return err
			}
			want = &isDefault
		}
		return c.checkDefault(l, name, want)
	})
}

// Fields EditProfile writes: a profile's own label, its default tags
// and whether it is the instance default. The schema has its own edit
// (EditProfileSchema); search and ranking settings are edited in the
// file.
const (
	ProfileFieldDescription = "description"
	ProfileFieldTags        = "tags"
	ProfileFieldDefault     = "default"
)

// EditProfile applies mutate to profile name as the config file at path
// defines it, then writes the fields mutate names (the ProfileField
// constants) whose value it changed, and returns those. mutate sees
// Default true when the file makes name its default, by profile.default
// or default: true. An empty description or tag set removes the key;
// the default is written by setDefault. On any error nothing is
// written: a profile the file does not define (ErrProfileNotInLayer), a
// field outside the three, a mutate error, or a section that would
// break a profile rule. The file alone is checked: see
// Cascade.EditProfile.
func EditProfile(path, name string, mutate func(p *FocusProfile) (fields []string, err error)) ([]string, error) {
	return (*Cascade)(nil).EditProfile(path, name, mutate)
}

// EditProfile is EditProfile checked against the whole cascade: also
// refused (ErrCascadeOverrules) when, with the edited file, the merged
// config would break a profile rule or, when mutate names the default,
// its default would not be what mutate asked (name the default, or name
// no longer the default it sets), even when this file already says so.
func (c *Cascade) EditProfile(path, name string, mutate func(p *FocusProfile) (fields []string, err error)) ([]string, error) {
	var changed []string
	err := EditLayer(path, func(l *Layer) error {
		if !l.Has("profile", "profiles", name) {
			return fmt.Errorf("%w: %s in %s", ErrProfileNotInLayer, name, l.Path())
		}
		var p FocusProfile
		if _, err := l.Decode(&p, "profile", "profiles", name); err != nil {
			return err
		}
		var def string
		if _, err := l.Decode(&def, "profile", "default"); err != nil {
			return err
		}
		p.Default = p.Default || def == name
		before := p
		before.Tags = slices.Clone(p.Tags)
		fields, err := mutate(&p)
		if err != nil {
			return err
		}
		var want *bool
		for _, f := range fields {
			var same bool
			switch f {
			case ProfileFieldDescription:
				same = p.Description == before.Description
				if !same {
					err = setOrDelete(l, p.Description, p.Description == "", "profile", "profiles", name, f)
				}
			case ProfileFieldTags:
				same = slices.Equal(p.Tags, before.Tags)
				if !same {
					err = setOrDelete(l, p.Tags, len(p.Tags) == 0, "profile", "profiles", name, f)
				}
			case ProfileFieldDefault:
				isDefault := p.Default
				want = &isDefault
				same = p.Default == before.Default
				if !same {
					err = setDefault(l, name, p.Default)
				}
			default:
				err = fmt.Errorf("config: profile field %q is not editable here", f)
			}
			if err != nil {
				return err
			}
			if !same && !slices.Contains(changed, f) {
				changed = append(changed, f)
			}
		}
		if err := validateLayerProfiles(l); err != nil {
			return err
		}
		return c.checkDefault(l, name, want)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// setOrDelete writes value at keys, or removes the key when empty.
func setOrDelete(l *Layer, value any, empty bool, keys ...string) error {
	if empty {
		l.Delete(keys...)
		return nil
	}
	return l.Set(value, keys...)
}

// setDefault makes profile name the file's default (on) or stops it
// being the default (off). On points profile.default at name and drops
// the default: true mark from every profile in the file, so the
// section keeps exactly one default. Off clears profile.default when it
// names name and drops name's own mark, leaving the file no default
// pointer; a profile that was not the default is left alone. Then the
// section is checked.
func setDefault(l *Layer, name string, on bool) error {
	var def string
	if _, err := l.Decode(&def, "profile", "default"); err != nil {
		return err
	}
	if on {
		for _, other := range l.Keys("profile", "profiles") {
			l.Delete("profile", "profiles", other, "default")
		}
		if err := l.Set(name, "profile", "default"); err != nil {
			return err
		}
		return validateLayerProfiles(l)
	}
	l.Delete("profile", "profiles", name, "default")
	if def == name {
		if err := l.Set("", "profile", "default"); err != nil {
			return err
		}
	}
	return validateLayerProfiles(l)
}

// validateLayerProfiles checks the file's profile section against the
// profile rules (ValidateProfiles).
func validateLayerProfiles(l *Layer) error {
	var section ProfileConfig
	if _, err := l.Decode(&section, "profile"); err != nil {
		return err
	}
	return ValidateProfiles(section)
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
	return validateLayerProfiles(l)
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
