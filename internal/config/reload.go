package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	kitconfig "hop.top/kit/go/core/config"
)

// A running dpkms holds its config in a kit Reloadable: readers take
// Snapshot() per request, and Reload (SIGHUP, or the aps profile
// subscriber after a write) loads the files again through the same
// Options, runs the resolve step (Finalize) and ValidateServe, and swaps
// only when nothing outside the profile section changed.

// NewReloadable loads the config through opts and wraps it in a kit
// Reloadable that validates every candidate with ValidateServe, the
// start config included: start and reload refuse the same files. Pass
// the publisher, topics and source as reload options.
//
// noteRule, when non-nil, gets the profile rule each validated
// candidate breaks (RefusedRule: a fixed name, "" for none). It runs in
// the reloading goroutine under Reload's lock, before the refusal event
// is published, so a publisher can name the rule of the refusal it
// reports.
func NewReloadable(opts kitconfig.Options, noteRule func(rule string), options ...kitconfig.ReloadOption) (*kitconfig.Reloadable[Config], error) {
	var cfg Config
	if err := kitconfig.Load(&cfg, opts); err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	validate := ValidateServe
	if noteRule != nil {
		validate = func(c *Config) error {
			err := ValidateServe(c)
			noteRule(RefusedRule(err))
			return err
		}
	}
	options = append(options, kitconfig.WithReloadValidate(validate))
	return kitconfig.New(&cfg, opts, options...)
}

// RefusedRule is the fixed name of the profile rule err reports, ""
// when it reports none.
func RefusedRule(err error) string {
	var rule *ProfileRuleError
	if errors.As(err, &rule) {
		return rule.Rule
	}
	return ""
}

// ErrConfigFixed refuses a reload of an instance that holds its config
// fixed (built without loader options). Its text is fixed.
var ErrConfigFixed = errors.New("config: this instance holds its config fixed; the change applies at next start")

// ValidateServe is the validation hook of a running instance's
// Reloadable: the checks every load runs, then the profile rules.
func ValidateServe(cfg *Config) error {
	if err := ValidateProfiles(cfg.Profile); err != nil {
		return err
	}
	if err := checkLoaded(cfg); err != nil {
		return &checkError{err: err}
	}
	return nil
}

// checkError marks a failed load-time check found by ValidateServe, so
// ReloadError reports a validation failure, not a load failure.
type checkError struct{ err error }

func (e *checkError) Error() string { return e.err.Error() }
func (e *checkError) Unwrap() error { return e.err }

// Profile rule names. A ProfileRuleError carries one; it is fixed text,
// safe to log at any level.
const (
	ProfileRuleSeveralDefaults = "more than one default"
	ProfileRuleDefaultConflict = "default conflict"
	ProfileRuleInvalidName     = "invalid profile name"
)

// ProfileRuleError is a profile section that breaks a rule. Rule is a
// fixed name; Detail names the profiles involved and goes to debug logs
// only.
type ProfileRuleError struct {
	Rule   string
	Detail string
}

func (e *ProfileRuleError) Error() string {
	return "config: profile section invalid (" + e.Rule + "): " + e.Detail
}

// ValidateProfiles checks a profile section: every name is a valid
// profile name, at most one profile is marked default: true, and a
// marked default agrees with profile.default.
func ValidateProfiles(pc ProfileConfig) error {
	for _, name := range slices.Sorted(maps.Keys(pc.Profiles)) {
		if err := ValidateProfileName(name); err != nil {
			return &ProfileRuleError{Rule: ProfileRuleInvalidName, Detail: err.Error()}
		}
	}
	return profileDefaultRules(pc)
}

// profileDefaultRules is the part of ValidateProfiles every load runs:
// at most one profile marked default: true, agreeing with
// profile.default.
func profileDefaultRules(pc ProfileConfig) error {
	var inline []string
	for _, name := range slices.Sorted(maps.Keys(pc.Profiles)) {
		if pc.Profiles[name].Default {
			inline = append(inline, name)
		}
	}
	switch {
	case len(inline) > 1:
		return &ProfileRuleError{Rule: ProfileRuleSeveralDefaults, Detail: fmt.Sprintf(
			"profiles %s have default:true; only one may be default", quoteAll(inline))}
	case len(inline) == 1 && pc.Default != "" && pc.Default != inline[0]:
		return &ProfileRuleError{Rule: ProfileRuleDefaultConflict, Detail: fmt.Sprintf(
			"profile.default %q conflicts with profile %q default:true", pc.Default, inline[0])}
	}
	return nil
}

func quoteAll(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = fmt.Sprintf("%q", n)
	}
	return strings.Join(q, " and ")
}

// EffectiveDefault is the instance's default profile as serve resolves
// it on each read: profile.default when set, else the one profile marked
// default: true, else the only profile, else none. It never writes into
// the section.
func (p ProfileConfig) EffectiveDefault() string {
	if p.Default != "" {
		return p.Default
	}
	var marked []string
	for name, fp := range p.Profiles {
		if fp.Default {
			marked = append(marked, name)
		}
	}
	if len(marked) == 1 {
		return marked[0]
	}
	if len(p.Profiles) == 1 {
		for name := range p.Profiles {
			return name
		}
	}
	return ""
}

// ReloadRefusedError is a refused reload, stated without values: its
// text names config paths and fixed rule names only, so it is safe to
// log at any level. The cause (which may quote the file) stays reachable
// through errors.Unwrap for a debug log.
type ReloadRefusedError struct {
	msg   string
	cause error
}

func (e *ReloadRefusedError) Error() string { return e.msg }
func (e *ReloadRefusedError) Unwrap() error { return e.cause }

// ReloadError restates an error from Reloadable.Reload without values:
//   - a change outside the profile section: restart needed, naming the
//     changed paths;
//   - a profile rule: the rule's fixed name;
//   - any other failed check, or a file that does not load or resolve:
//     a fixed sentence.
//
// The running instance keeps its config in every case. nil stays nil,
// and an error wrapping ErrConfigFixed restates as ErrConfigFixed.
func ReloadError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrConfigFixed) {
		return ErrConfigFixed
	}
	var imm *kitconfig.ErrImmutableChanged
	var rule *ProfileRuleError
	var check *checkError
	keeps := "; the running instance keeps its current config"
	switch {
	case errors.As(err, &imm):
		return &ReloadRefusedError{cause: err, msg: "config reload refused: restart needed: " +
			strings.Join(imm.Paths, ", ") + " changed (only the profile section reloads; restart dpkms to apply the rest)"}
	case errors.As(err, &rule):
		return &ReloadRefusedError{cause: err, msg: "config reload refused: profile section invalid (" + rule.Rule + ")" + keeps}
	case errors.As(err, &check):
		return &ReloadRefusedError{cause: err, msg: "config reload refused: the config does not validate" + keeps}
	default:
		return &ReloadRefusedError{cause: err, msg: "config reload refused: the config does not load" + keeps}
	}
}
