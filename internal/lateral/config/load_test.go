package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad_ProjectOverridesUser(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "user.yaml")
	proj := filepath.Join(dir, "project.yaml")
	if err := os.WriteFile(user, []byte("scoring:\n  weights:\n    session_topic: 0.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proj, []byte("scoring:\n  weights:\n    session_topic: 0.2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(LoadOptions{
		UserConfigPath:    user,
		ProjectConfigPath: proj,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scoring.Weights.SessionTopic != 0.2 {
		t.Fatalf("project layer should win, got %v", cfg.Scoring.Weights.SessionTopic)
	}
}

func TestEffectiveForStrategy_LayersStrategyOnTop(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "lateral.yaml")
	strategy := filepath.Join(dir, "lateral.sibling-repo.yaml")
	if err := os.WriteFile(base, []byte("scoring:\n  weights:\n    session_topic: 0.5\n    capture_window: 0.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strategy, []byte("scoring:\n  weights:\n    session_topic: 0.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := EffectiveForStrategy(LoadOptions{ProjectConfigPath: base}, strategy)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scoring.Weights.SessionTopic != 0.7 {
		t.Fatalf("strategy override should win, got %v", cfg.Scoring.Weights.SessionTopic)
	}
	if cfg.Scoring.Weights.CaptureWindow != 0.3 {
		t.Fatalf("base value should survive when strategy didn't touch it, got %v", cfg.Scoring.Weights.CaptureWindow)
	}
}

func TestLoad_DefaultsApplyWhenNoFiles(t *testing.T) {
	cfg, err := Load(LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Scoring.Weights.SessionTopic != 0.5 {
		t.Fatalf("default SessionTopic=0.5 expected, got %v", cfg.Scoring.Weights.SessionTopic)
	}
	if cfg.Lifecycle.SoftDeleteDays != 30 {
		t.Fatalf("default SoftDeleteDays=30 expected, got %v", cfg.Lifecycle.SoftDeleteDays)
	}
	if cfg.Jobs.EngineKind != "memory" {
		t.Fatalf("default Jobs.EngineKind=memory expected, got %q", cfg.Jobs.EngineKind)
	}
}

// Auto-promotion defaults to two distinct discovering parents; a layer
// raises it, and an explicit 0 turns it off.
func TestLoad_PromoteAfterDiscoveries(t *testing.T) {
	cfg, err := Load(LoadOptions{})
	if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != 2 {
		t.Fatalf("default: %+v, %v", cfg.Lifecycle, err)
	}
	for yaml, want := range map[string]int{
		"lifecycle:\n  promote_after_discoveries: 4\n": 4,
		"lifecycle:\n  promote_after_discoveries: 0\n": 0,
	} {
		p := filepath.Join(t.TempDir(), "lateral.yaml")
		if err := os.WriteFile(p, []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(LoadOptions{ProjectConfigPath: p})
		if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != want {
			t.Fatalf("%q: got %d (%v), want %d", yaml, cfg.Lifecycle.PromoteAfterDiscoveries, err, want)
		}
	}
}

// The environment overrides files and defaults for every key, through
// kit's EnvLayer naming: <prefix>_<KEY with dots as underscores>.
func TestLoad_EnvOverridesFilesAndDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lateral.yaml")
	if err := os.WriteFile(p, []byte("lifecycle:\n  promote_after_discoveries: 4\n  soft_delete_days: 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES", "3")
	t.Setenv("CTXT_LATERAL_SCORING_WEIGHTS_SESSION_TOPIC", "0.9")
	t.Setenv("CTXT_LATERAL_JOBS_ENGINE_KIND", "sqlite")
	cfg, err := Load(LoadOptions{ProjectConfigPath: p, EnvPrefix: "CTXT_LATERAL"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Lifecycle.PromoteAfterDiscoveries != 3 {
		t.Errorf("env did not beat the file: %d", cfg.Lifecycle.PromoteAfterDiscoveries)
	}
	if cfg.Lifecycle.SoftDeleteDays != 9 {
		t.Errorf("a key with no env lost its file value: %d", cfg.Lifecycle.SoftDeleteDays)
	}
	if cfg.Scoring.Weights.SessionTopic != 0.9 || cfg.Jobs.EngineKind != "sqlite" {
		t.Errorf("env keys not applied: %+v %+v", cfg.Scoring.Weights, cfg.Jobs)
	}
	// Without a prefix the environment is not read.
	cfg, _ = Load(LoadOptions{ProjectConfigPath: p})
	if cfg.Lifecycle.PromoteAfterDiscoveries != 4 {
		t.Errorf("env read without a prefix: %d", cfg.Lifecycle.PromoteAfterDiscoveries)
	}
}

// A negative threshold is a configuration error, from a file or the env.
func TestLoad_RejectsNegativePromoteAfter(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lateral.yaml")
	if err := os.WriteFile(p, []byte("lifecycle:\n  promote_after_discoveries: -1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(LoadOptions{ProjectConfigPath: p}); err == nil {
		t.Error("a negative threshold in a file was accepted")
	}
	t.Setenv("CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES", "-2")
	if _, err := Load(LoadOptions{EnvPrefix: "CTXT_LATERAL"}); err == nil {
		t.Error("a negative threshold in the env was accepted")
	}
}

// Highest wins: defaults < system < user < project < extra files (a
// per-strategy file last) < environment < explicit overrides.
func TestLoad_PrecedenceLadder(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	proj := write("project.yaml", "lifecycle:\n  promote_after_discoveries: 4\n")
	extra := write("extra.yaml", "lifecycle:\n  promote_after_discoveries: 5\n")
	strategy := write("strategy.yaml", "lifecycle:\n  promote_after_discoveries: 6\n")
	cfg, err := EffectiveForStrategy(LoadOptions{ProjectConfigPath: proj}, strategy)
	if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != 6 {
		t.Errorf("strategy file over project: %+v, %v", cfg.Lifecycle, err)
	}
	// An explicit extra file is the highest file layer on its own; a
	// strategy file is appended after the extras.
	cfg, err = EffectiveForStrategy(LoadOptions{ProjectConfigPath: proj, ExtraConfigPaths: []string{extra}}, strategy)
	if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != 6 {
		t.Errorf("strategy file after extras: %+v, %v", cfg.Lifecycle, err)
	}
	cfg, err = Load(LoadOptions{ProjectConfigPath: proj, ExtraConfigPaths: []string{extra}})
	if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != 5 {
		t.Errorf("extra file over project: %+v, %v", cfg.Lifecycle, err)
	}
	t.Setenv("CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES", "7")
	cfg, err = EffectiveForStrategy(LoadOptions{ProjectConfigPath: proj, ExtraConfigPaths: []string{extra}, EnvPrefix: "CTXT_LATERAL"}, strategy)
	if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != 7 {
		t.Errorf("env over every file: %+v, %v", cfg.Lifecycle, err)
	}
	cfg, err = Load(LoadOptions{EnvPrefix: "CTXT_LATERAL", Overrides: map[string]any{"lifecycle": map[string]any{"promote_after_discoveries": 8}}})
	if err != nil || cfg.Lifecycle.PromoteAfterDiscoveries != 8 {
		t.Errorf("explicit override over env: %+v, %v", cfg.Lifecycle, err)
	}
}

// An env value that cannot be the key's type is an error that names it,
// before anything is loaded.
func TestLoad_BadEnvValueIsAnError(t *testing.T) {
	t.Setenv("CTXT_LATERAL_LIFECYCLE_PROMOTE_AFTER_DISCOVERIES", "two")
	_, err := Load(LoadOptions{EnvPrefix: "CTXT_LATERAL"})
	if err == nil || !strings.Contains(err.Error(), "promote_after_discoveries") {
		t.Fatalf("got %v", err)
	}
}
