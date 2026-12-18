package urlfilter

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
)

// ConfigKey is the config key Config is read from.
const ConfigKey = "capture.url_filter"

// Scope prefixes of the hygiene layers in Rule.Scope:
// "preset:<level>/<category>" for a shipped category (the level is the
// lowest one that enables it), "preset:strict" for the credential-key
// check and "custom:<name>" for a user category.
const (
	ScopePresetPrefix = "preset:"
	ScopeCustomPrefix = "custom:"
)

// Hygiene selects the shipped noise presets and user categories, read
// from capture.url_filter.hygiene at global, browser or profile scope.
// A narrower scope overrides the level and each category it names.
type Hygiene struct {
	// Preset is off, minimal, default or strict; "" inherits (globally:
	// ShippedLevel).
	Preset string `mapstructure:"preset" yaml:"preset,omitempty"`
	// Categories turns single shipped categories on or off over the
	// level.
	Categories map[string]bool `mapstructure:"categories" yaml:"categories,omitempty"`
	// Custom holds user categories of deny rules (url_filter syntax).
	Custom map[string]CustomCategory `mapstructure:"custom" yaml:"custom,omitempty"`
}

// CustomCategory is one user category.
type CustomCategory struct {
	Deny []string `mapstructure:"deny" yaml:"deny,omitempty"`
}

// overlay returns h with a narrower scope's (or later layer's) settings
// on top: a set preset and every named category replace, custom deny
// lists accumulate. It never writes to h's maps.
func (h Hygiene) overlay(o Hygiene) Hygiene {
	out := h
	if o.Preset != "" {
		out.Preset = o.Preset
	}
	if len(o.Categories) > 0 {
		out.Categories = maps.Clone(h.Categories)
		if out.Categories == nil {
			out.Categories = make(map[string]bool, len(o.Categories))
		}
		maps.Copy(out.Categories, o.Categories)
	}
	if len(o.Custom) > 0 {
		out.Custom = maps.Clone(h.Custom)
		if out.Custom == nil {
			out.Custom = make(map[string]CustomCategory, len(o.Custom))
		}
		for name, c := range o.Custom {
			out.Custom[name] = CustomCategory{Deny: appendUnique(nil, out.Custom[name].Deny, c.Deny)}
		}
	}
	return out
}

// validate rejects an unknown level or category name: a typo would
// otherwise leave a category silently on or off.
func (h Hygiene) validate(scope string) error {
	if h.Preset != "" && levelRank(h.Preset) < 0 {
		return fmt.Errorf("urlfilter: %s hygiene preset %q: want one of %s", scope, h.Preset, strings.Join(Levels(), ", "))
	}
	for _, name := range sortedKeys(h.Categories) {
		if _, ok := lookupCategory(name); !ok {
			return fmt.Errorf("urlfilter: %s hygiene category %q: want one of %s", scope, name, strings.Join(Categories(), ", "))
		}
	}
	return nil
}

// Resolved returns the level in effect (ShippedLevel when none is set)
// and the shipped categories it enables once the category overrides
// apply, in evaluation order.
func (h Hygiene) Resolved() (level string, enabled []string) {
	level = h.Preset
	if level == "" {
		level = ShippedLevel
	}
	byLevel := LevelCategories(level)
	for _, c := range categories {
		on, set := h.Categories[c.name]
		if !set {
			on = slices.Contains(byLevel, c.name)
		}
		if on {
			enabled = append(enabled, c.name)
		}
	}
	return level, enabled
}

// layers compiles the effective hygiene into filter layers: the
// credential-key check, then each enabled shipped category, then each
// custom category.
func (h Hygiene) layers() []Layer {
	level, enabled := h.Resolved()
	var out []Layer
	if LevelChecksCredentialKeys(level) {
		out = append(out, Layer{Scope: ScopePresetPrefix + LevelStrict, denyQueryKeys: credentialQueryKeys})
	}
	for _, name := range enabled {
		c, _ := lookupCategory(name)
		out = append(out, Layer{
			Scope:        ScopePresetPrefix + c.level + "/" + c.name,
			Rules:        Rules{Deny: c.deny},
			segmentPaths: true,
		})
	}
	for _, name := range sortedKeys(h.Custom) {
		out = append(out, Layer{Scope: ScopeCustomPrefix + name, Rules: Rules{Deny: h.Custom[name].Deny}})
	}
	return out
}

// hasQueryKey reports whether rawQuery carries one of keys as a whole
// key, compared case-insensitively after unescaping. Both & and ; split
// pairs, as servers differ on ;.
func hasQueryKey(rawQuery string, keys []string) bool {
	for _, pair := range strings.FieldsFunc(rawQuery, func(r rune) bool { return r == '&' || r == ';' }) {
		k, _, _ := strings.Cut(pair, "=")
		if u, err := url.QueryUnescape(k); err == nil {
			k = u
		}
		k = strings.TrimSpace(k)
		for _, want := range keys {
			if strings.EqualFold(k, want) {
				return true
			}
		}
	}
	return false
}

// DisplayURL is rawURL as a report may show it for decision d: without
// its query and fragment when d refused a credential key, so the
// credential value is never printed; unchanged otherwise.
func DisplayURL(rawURL string, d Decision) string {
	if d.Reason != ReasonCredentialQueryKey {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "[URL withheld]"
	}
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment, u.User = "", false, "", "", nil
	return u.String() + "?[query withheld]"
}

// LoweringFrom applies the layer rule: a hygiene setting that lowers
// protection (preset off or minimal, a category turned off) counts only
// from a config layer the user owns. c is the config merged from every
// layer, trusted the one merged without the project layer, which a
// cloned repository can supply. Every lowering setting of c that trusted
// does not hold is replaced by trusted's value at that scope. Settings
// that raise protection are kept from every layer. ignored names each
// replaced key, never its value, sorted.
func (c Config) LoweringFrom(trusted Config) (out Config, ignored []string) {
	out = c
	var h Hygiene
	h, ignored = lowerFrom(c.Hygiene, trusted.Hygiene, ConfigKey+".hygiene", ignored)
	out.Hygiene = h
	if len(c.Browsers) > 0 {
		out.Browsers = make(map[string]BrowserConfig, len(c.Browsers))
	}
	for _, bk := range sortedKeys(c.Browsers) {
		b, tb := c.Browsers[bk], trusted.Browsers[bk]
		prefix := ConfigKey + ".browsers." + bk
		b.Hygiene, ignored = lowerFrom(b.Hygiene, tb.Hygiene, prefix+".hygiene", ignored)
		if len(b.Profiles) > 0 {
			profiles := make(map[string]ProfileConfig, len(b.Profiles))
			for _, pk := range sortedKeys(b.Profiles) {
				p := b.Profiles[pk]
				p.Hygiene, ignored = lowerFrom(p.Hygiene, tb.Profiles[pk].Hygiene, prefix+".profiles."+pk+".hygiene", ignored)
				profiles[pk] = p
			}
			b.Profiles = profiles
		}
		out.Browsers[bk] = b
	}
	slices.Sort(ignored)
	return out, ignored
}

func lowerFrom(h, trusted Hygiene, key string, ignored []string) (Hygiene, []string) {
	if lowersLevel(h.Preset) && h.Preset != trusted.Preset {
		h.Preset = trusted.Preset
		ignored = append(ignored, key+".preset")
	}
	var cats map[string]bool
	for _, name := range sortedKeys(h.Categories) {
		if h.Categories[name] {
			continue
		}
		if tv, ok := trusted.Categories[name]; ok && !tv {
			continue
		}
		if cats == nil {
			cats = maps.Clone(h.Categories)
		}
		if tv, ok := trusted.Categories[name]; ok {
			cats[name] = tv
		} else {
			delete(cats, name)
		}
		ignored = append(ignored, key+".categories."+name)
	}
	if cats != nil {
		h.Categories = cats
	}
	return h, ignored
}

func lowersLevel(level string) bool {
	r := levelRank(level)
	return r >= 0 && r < levelRank(ShippedLevel)
}
