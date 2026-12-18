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

// ErrNotInCascade is a profile edit, through a Cascade, of a file the
// cascade does not load: the merged check could not see the edit.
var ErrNotInCascade = errors.New("the config file is not one the instance loads")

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
// load is refused (ErrNotInCascade). The project file is the one found
// from the working directory when the cascade was built.
func (c *Cascade) checkDefault(l *Layer, name string, want *bool) error {
	if c == nil {
		return nil
	}
	opts := c.opts
	opts.ExtraConfigPaths = slices.Clone(c.opts.ExtraConfigPaths)
	var slots []*string
	for _, slot := range []*string{&opts.SystemConfigPath, &opts.UserConfigPath, &opts.ProjectConfigPath} {
		if *slot != "" && samePath(*slot, l.Path()) {
			slots = append(slots, slot)
		}
	}
	for i := range opts.ExtraConfigPaths {
		if samePath(opts.ExtraConfigPaths[i], l.Path()) {
			slots = append(slots, &opts.ExtraConfigPaths[i])
		}
	}
	if len(slots) == 0 {
		return fmt.Errorf("%w: %s; it loads %s", ErrNotInCascade, l.Path(), c.files())
	}

	data, err := l.encode()
	if err != nil {
		return err
	}
	tmp, cleanup, err := writeBeside(l.Path(), data)
	if err != nil {
		return fmt.Errorf("config: check profile edit: %w", err)
	}
	defer cleanup()
	for _, slot := range slots {
		*slot = tmp
	}

	var merged Config
	origins, err := kitconfig.LoadWithOrigins(&merged, opts)
	if err != nil {
		return fmt.Errorf("config: check profile edit against the cascade: %w", err)
	}
	pc := merged.Profile
	setBy := defaultSources(pc, origins, tmp)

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

// files names, comma-separated, the config files the cascade loads, or
// "no file".
func (c *Cascade) files() string {
	var names []string
	for _, p := range append([]string{c.opts.SystemConfigPath, c.opts.UserConfigPath, c.opts.ProjectConfigPath}, c.opts.ExtraConfigPaths...) {
		if p != "" {
			names = append(names, p)
		}
	}
	if len(names) == 0 {
		return "no file"
	}
	return strings.Join(names, ", ")
}

// writeBeside writes data to a new hidden file next to the file at path
// (its target, when path is a symlink, as Layer.Save writes), keeping
// its extension, and returns the new file's name and a func removing
// it. A missing directory is created, and removed again by that func
// when still empty, so nothing is left outside the file's own
// directory or behind a refused edit.
func writeBeside(path string, data []byte) (string, func(), error) {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	dir := filepath.Dir(path)
	var created []string // deepest first
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); !os.IsNotExist(err) || filepath.Dir(d) == d {
			break
		}
		created = append(created, d)
	}
	removeDirs := func() {
		for _, d := range created {
			_ = os.Remove(d)
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		removeDirs()
		return "", nil, err
	}
	ext := filepath.Ext(path)
	f, err := os.CreateTemp(dir, "."+strings.TrimSuffix(filepath.Base(path), ext)+".check-*"+ext)
	if err != nil {
		removeDirs()
		return "", nil, err
	}
	cleanup := func() {
		_ = os.Remove(f.Name())
		removeDirs()
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return "", nil, err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return f.Name(), cleanup, nil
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
