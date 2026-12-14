//go:build !windows

package cmd

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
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
	r, err := config.NewReloadable(opts, nil)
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

// A serve holds SIGHUP from its first steps: one arriving before the
// reload watch registers (a dpkms profile command finding the pidfile
// early, or a hand-sent kill -HUP) is dropped instead of ending the
// process with no drain. The helper process takes SIGHUP right after
// holding it and must exit cleanly.
func TestServeHoldsSIGHUPBeforeWatch(t *testing.T) {
	child := exec.Command(os.Args[0], "-test.run=^TestHelperEarlySIGHUP$") // #nosec G204 -- this test binary
	child.Env = append(os.Environ(), "SERVE_TEST_EARLY_SIGHUP=1")
	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("helper ended by SIGHUP: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "survived") {
		t.Fatalf("helper output = %q", out)
	}
}

// TestHelperEarlySIGHUP is the body of TestServeHoldsSIGHUPBeforeWatch.
func TestHelperEarlySIGHUP(t *testing.T) {
	if os.Getenv("SERVE_TEST_EARLY_SIGHUP") != "1" {
		t.Skip("helper process body; skipped in normal runs")
	}
	holdReloadSignal()
	_ = syscall.Kill(os.Getpid(), syscall.SIGHUP)
	time.Sleep(200 * time.Millisecond)
	fmt.Println("survived")
	os.Exit(0)
}

// runServe holds SIGHUP before anything else that can take time, starts
// the reload watch and records its reload state before it writes the
// pidfile: a command that finds the pidfile finds an instance that
// takes SIGHUP as reload and records the outcome.
func TestRunServeOrdersReloadBeforePidfile(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "serve.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	pos := map[string]token.Pos{}
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "runServe" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var name string
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				name = fun.Name
			case *ast.SelectorExpr:
				if x, ok := fun.X.(*ast.Ident); ok {
					name = x.Name + "." + fun.Sel.Name
				}
			}
			if _, seen := pos[name]; !seen {
				pos[name] = call.Pos()
			}
			return true
		})
	}
	order := []string{"holdReloadSignal", "resolveInstanceName", "watchConfigReload", "recordReloads", "pidfile.Write"}
	for i, name := range order {
		if pos[name] == token.NoPos {
			t.Fatalf("runServe does not call %s", name)
		}
		if i > 0 && pos[order[i-1]] > pos[name] {
			t.Errorf("runServe calls %s after %s; want order %v", order[i-1], name, order)
		}
	}
}
