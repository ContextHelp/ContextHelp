//go:build !windows

package cmd

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// SIGHUP is not a stop signal: it reloads the config, so a serve whose
// terminal closes keeps running. SIGUSR2 is the restart signal.
func TestServeStopSignals(t *testing.T) {
	if slices.Contains(stopSignals, os.Signal(syscall.SIGHUP)) {
		t.Errorf("stop signals %v include SIGHUP", stopSignals)
	}
	for _, want := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR2} {
		if !slices.Contains(stopSignals, want) {
			t.Errorf("stop signals %v lack %v", stopSignals, want)
		}
	}
}

// SIGUSR2 (dpkms reboot) drains and stops like a shutdown, logged as a
// restart.
func TestComponentRunner_RestartSignal(t *testing.T) {
	sigs := make(chan os.Signal, 1)
	log := &syncBuffer{}
	r := &componentRunner{
		components: []component{blockUntilCancelled("workers")},
		signals:    sigs,
		drain:      5 * time.Second,
		log:        log,
	}
	done := runAsync(r)
	sigs <- syscall.SIGUSR2
	if err := awaitRun(t, done, 3*time.Second); err != nil {
		t.Fatalf("restart returned %v; log = %q", err, log.String())
	}
	if !strings.Contains(log.String(), "Received SIGUSR2 — restarting") {
		t.Errorf("log = %q, want the restart line", log.String())
	}
}

// SIGHUP to the serve process reloads the profile section from the
// config file it started with.
func TestSIGHUPReloadsProfiles(t *testing.T) {
	// A process-wide SIGHUP subscriber of the test's own keeps the
	// default action (exit) away should the watch not be registered yet.
	guard := make(chan os.Signal, 4)
	signal.Notify(guard, syscall.SIGHUP)
	defer signal.Stop(guard)

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv(config.EnvConfigPath, "")
	for _, k := range serveEnv {
		t.Setenv(k, "")
	}
	path := filepath.Join(dir, "dpkms.yaml")
	write := func(body string) {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("profile:\n  default: a\n  profiles:\n    a: {}\n")
	opts, err := config.LoadOptions(binName, "", []string{path}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := config.NewReloadable(opts)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	watchConfigReload(ctx, r)

	write("profile:\n  default: b\n  profiles:\n    a: {}\n    b: {}\n")
	deadline := time.Now().Add(5 * time.Second)
	for r.Snapshot().Profile.Default != "b" {
		if time.Now().After(deadline) {
			t.Fatalf("profile.default = %q after SIGHUP, want b", r.Snapshot().Profile.Default)
		}
		if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
