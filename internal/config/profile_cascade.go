package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	kitconfig "hop.top/kit/go/core/config"
)

// ErrCascadeOverrules is a profile edit of one config file that the
// rest of the cascade overrules: with the edit, the merged config would
// break a profile rule (and no command could load it), or its default
// would not be the one the edit asked for.
var ErrCascadeOverrules = errors.New("another config source overrules this edit")

// Cascade is what an instance loads its config from: the bin's
// system, user and project files, the -c files, the environment and
// the -c key=value overrides. A profile edit made through a Cascade is
// checked against the merged result before its file is written, since
// a file valid on its own can still break the merge. A nil Cascade
// checks the edited file only.
type Cascade struct {
	opts kitconfig.Options
}

// NewCascade is the cascade a bin run with these -c paths and
// overrides loads (LoadWithOverrides with no single-file override).
func NewCascade(bin string, extraPaths []string, overrides map[string]any) (*Cascade, error) {
	opts, err := LoadOptions(bin, "", extraPaths, overrides)
	if err != nil {
		return nil, err
	}
	return &Cascade{opts: opts}, nil
}

// checkDefault loads the cascade with l's unsaved contents standing in
// for l's file. It refuses (ErrCascadeOverrules) a merged profile
// section that breaks the default rules and, when want is set, one
// whose default would not be what the edit of name asked: name the
// instance default (*want), or name no longer the default it sets
// (!*want; a single profile still defaults to itself). The message
// names the sources that set the default. A file the cascade does not
// load is not checked.
func (c *Cascade) checkDefault(l *Layer, name string, want *bool) error {
	if c == nil {
		return nil
	}
	data, err := l.encode()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "contexthelp-profile-check-*.yaml")
	if err != nil {
		return fmt.Errorf("config: check profile edit: %w", err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: check profile edit: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: check profile edit: %w", err)
	}

	opts := c.opts
	opts.ExtraConfigPaths = slices.Clone(c.opts.ExtraConfigPaths)
	found := false
	swap := func(slot *string) {
		if *slot != "" && samePath(*slot, l.Path()) {
			*slot, found = tmp.Name(), true
		}
	}
	swap(&opts.SystemConfigPath)
	swap(&opts.UserConfigPath)
	swap(&opts.ProjectConfigPath)
	for i := range opts.ExtraConfigPaths {
		swap(&opts.ExtraConfigPaths[i])
	}
	if !found {
		return nil
	}

	var merged Config
	origins, err := kitconfig.LoadWithOrigins(&merged, opts)
	if err != nil {
		return fmt.Errorf("config: check profile edit against the cascade: %w", err)
	}
	pc := merged.Profile
	setBy := defaultSources(pc, origins, tmp.Name())

	var rule *ProfileRuleError
	if err := profileDefaultRules(pc); errors.As(err, &rule) {
		return fmt.Errorf("%w: with this edit of %s the merged config breaks a profile rule (%s: %s); the default is also set by %s: change it there, or edit that file instead",
			ErrCascadeOverrules, l.Path(), rule.Rule, rule.Detail, setBy)
	} else if err != nil {
		return err
	}
	if want == nil {
		return nil
	}
	if got := pc.EffectiveDefault(); *want && got != name {
		return fmt.Errorf("%w: the instance default would stay %q, not %q: it is set by %s, which %s does not override",
			ErrCascadeOverrules, got, name, setBy, l.Path())
	}
	if !*want && pc.Default == name {
		return fmt.Errorf("%w: %q would stay the instance default: it is set by %s, which %s does not override",
			ErrCascadeOverrules, name, setBy, l.Path())
	}
	return nil
}

// defaultSources names, comma-separated, the sources other than the
// file at self that set the merged default: the one setting
// profile.default and those marking a profile default: true.
func defaultSources(pc ProfileConfig, origins map[string]kitconfig.KeyOrigin, self string) string {
	keys := []string{"profile.default"}
	for name, p := range pc.Profiles {
		if p.Default {
			keys = append(keys, "profile.profiles."+name+".default")
		}
	}
	var names []string
	for _, k := range keys {
		o, ok := origins[k]
		if !ok {
			continue
		}
		var src string
		switch {
		case o.File != "":
			if samePath(o.File, self) {
				continue
			}
			src = o.File
		case o.Layer == kitconfig.LayerEnv:
			src = "the environment"
		case o.Layer == kitconfig.LayerOverride:
			src = "a -c key=value override"
		default:
			continue
		}
		if !slices.Contains(names, src) {
			names = append(names, src)
		}
	}
	if len(names) == 0 {
		return "another config source"
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// samePath reports whether a and b name the same file, comparing
// absolute paths with symlinks resolved where they exist.
func samePath(a, b string) bool {
	norm := func(p string) string {
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return r
		}
		if r, err := filepath.EvalSymlinks(filepath.Dir(p)); err == nil {
			return filepath.Join(r, filepath.Base(p))
		}
		return p
	}
	return norm(a) == norm(b)
}
