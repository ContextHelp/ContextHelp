package config

import (
	"fmt"

	"gopkg.in/yaml.v3"
	kitconfig "hop.top/kit/go/core/config"
)

// LoadOptions mirrors kit/core/config.Options for the slots lateral uses.
// Pass empty paths to skip a layer; the kit loader silently skips missing
// files in the System/User/Project slots (those are conventional locations,
// not user assertions). Missing files in ExtraConfigPaths are treated as
// errors per kit semantics (those are explicit -c <path> requests).
type LoadOptions struct {
	SystemConfigPath  string
	UserConfigPath    string
	ProjectConfigPath string
	ExtraConfigPaths  []string
	// EnvPrefix, e.g. "CTXT_LATERAL", turns on the environment layer: key
	// a.b_c reads <EnvPrefix>_A_B_C and beats every file layer.
	EnvPrefix string
}

// Load resolves the layered config into a typed Config. Defaults seed the
// result before any file layer is read; later layers overwrite earlier ones
// per kit semantics (project > user > system, then extras in order); the
// environment, when EnvPrefix is set, wins over all of them.
func Load(opts LoadOptions) (Config, error) {
	defaults := Defaults()
	overrides, err := envOverrides(opts.EnvPrefix, defaults)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{}
	err = kitconfig.Load(&cfg, kitconfig.Options{
		Defaults:          &defaults,
		SystemConfigPath:  opts.SystemConfigPath,
		UserConfigPath:    opts.UserConfigPath,
		ProjectConfigPath: opts.ProjectConfigPath,
		ExtraConfigPaths:  opts.ExtraConfigPaths,
		Overrides:         overrides,
	})
	if err != nil {
		return cfg, err
	}
	return cfg, cfg.validate()
}

// validate refuses values no policy can mean.
func (c Config) validate() error {
	if c.Lifecycle.PromoteAfterDiscoveries < 0 {
		return fmt.Errorf("lateral config: lifecycle.promote_after_discoveries is %d; use 0 to turn auto-promotion off, or a positive number",
			c.Lifecycle.PromoteAfterDiscoveries)
	}
	return nil
}

// envOverrides reads the environment through kit's EnvLayer for every key
// the config has and returns the values as kit override pairs. kit's
// loader reads the environment only when it is handed a Viper
// (config.Options.EnvPrefix is ignored otherwise, loader.go:136-138 and
// :188-196 in the pinned version), and even then Viper never feeds the typed
// result, so the env layer is applied as Options.Overrides, the layer
// that wins over files.
func envOverrides(prefix string, defaults Config) (map[string]any, error) {
	if prefix == "" {
		return nil, nil
	}
	raw, err := yaml.Marshal(defaults)
	if err != nil {
		return nil, fmt.Errorf("lateral config: env keys: %w", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("lateral config: env keys: %w", err)
	}
	env := kitconfig.EnvLayer{Prefix: prefix}
	var pairs []string
	for _, key := range leafKeys("", doc) {
		if v, ok := env.Lookup(key); ok {
			pairs = append(pairs, key+"="+v)
		}
	}
	_, overrides, err := kitconfig.ParseConfigArgs(pairs)
	if err != nil {
		return nil, fmt.Errorf("lateral config: environment: %w", err)
	}
	return overrides, nil
}

// leafKeys lists the dotted paths of a decoded document's scalar leaves.
func leafKeys(prefix string, node any) []string {
	m, ok := node.(map[string]any)
	if !ok {
		return []string{prefix}
	}
	var out []string
	for k, v := range m {
		p := k
		if prefix != "" {
			p = prefix + "." + k
		}
		out = append(out, leafKeys(p, v)...)
	}
	return out
}

// EffectiveForStrategy is Load with strategyOverridePath appended as the
// highest-priority extra layer. Use this to apply per-strategy overrides
// without hand-rolling a deep-merge — kit's loader does the right merge
// (scalars and slices replaced, maps merged).
func EffectiveForStrategy(opts LoadOptions, strategyOverridePath string) (Config, error) {
	if strategyOverridePath != "" {
		opts.ExtraConfigPaths = append(opts.ExtraConfigPaths, strategyOverridePath)
	}
	return Load(opts)
}
