package config

import (
	"fmt"
	"regexp"
	"strings"
)

// ProfileNameRule states what a profile name is. Every refusal of a
// profile name quotes it.
const ProfileNameRule = "a profile name is name or namespace:name (exactly one ':'), " +
	"each part lowercase letters, digits, hyphens and underscores, " +
	"starting with a letter or digit, at most 64 characters"

// profileNamePartRe is one part of a profile name. The config reader
// splits keys on "." and folds case, so a part outside it would not read
// back as written; ':' is not a key separator and survives.
var profileNamePartRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidateProfileName is the one check of a profile name, wherever one
// arrives: a config file's profile.profiles keys (load and reload), the
// profile write commands, profile events, and a request naming a
// profile. A name is one name part, or namespace:name with exactly one
// ':' between two name parts; the namespace form is accepted, never
// required. The error names the part of the rule the name broke, then
// the rule.
func ValidateProfileName(name string) error {
	if reason := profileNameFault(name); reason != "" {
		return fmt.Errorf("invalid profile name %q: %s; %s", name, reason, ProfileNameRule)
	}
	return nil
}

// profileNameFault is the part of the rule name breaks, "" for none.
func profileNameFault(name string) string {
	ns, local, namespaced := strings.Cut(name, ":")
	switch {
	case !namespaced && name == "":
		return "empty"
	case !namespaced && !profileNamePartRe.MatchString(name):
		return "not a valid name part"
	case !namespaced:
		return ""
	case strings.Contains(local, ":"):
		return "more than one ':'"
	case ns == "":
		return "empty namespace before ':'"
	case local == "":
		return "empty name after ':'"
	case !profileNamePartRe.MatchString(ns):
		return fmt.Sprintf("namespace %q is not a valid name part", ns)
	case !profileNamePartRe.MatchString(local):
		return fmt.Sprintf("name %q is not a valid name part", local)
	}
	return ""
}
