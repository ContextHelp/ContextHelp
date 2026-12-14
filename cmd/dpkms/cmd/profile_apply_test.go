package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// applyTestPort is the port recorded in the throwaway pidfile. Nothing
// binds it: the reload signal and the profile read are stubbed.
const applyTestPort = 47621

// fakeInstance stands in for a running dpkms: a pidfile in the test's
// run dir, a reload stub recording the pid it was sent to, and a profile
// read serving whatever serve returns.
type fakeInstance struct {
	mu       sync.Mutex
	signaled []int
	serve    func(reloaded bool) ([]dpkmsclient.Profile, error)
}

func (f *fakeInstance) reloads() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.signaled...)
}

// installInstance records an instance reading configPath on
// applyTestPort and swaps the apply seams for f.
func installInstance(t *testing.T, configPath string, f *fakeInstance) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv(config.EnvDataDir, dataDir)
	runDir, err := config.RunDir(dataDir)
	if err != nil {
		t.Fatalf("run dir: %v", err)
	}
	if err := pidfile.Write(runDir, pidfile.Info{PID: os.Getpid(), Port: applyTestPort, ConfigPath: configPath}); err != nil {
		t.Fatalf("pidfile: %v", err)
	}
	t.Cleanup(func() { _ = pidfile.Remove(runDir, applyTestPort) })

	prevReload, prevRead, prevWait := reloadInstance, instanceProfiles, applyWait
	t.Cleanup(func() { reloadInstance, instanceProfiles, applyWait = prevReload, prevRead, prevWait })
	applyWait = 300 * time.Millisecond
	reloadInstance = func(pid int) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.signaled = append(f.signaled, pid)
		return nil
	}
	instanceProfiles = func(_ context.Context, info pidfile.Info) ([]dpkmsclient.Profile, error) {
		if info.Port != applyTestPort {
			return nil, fmt.Errorf("read from port %d", info.Port)
		}
		return f.serve(len(f.reloads()) > 0)
	}
}

func slugs(names ...string) []dpkmsclient.Profile {
	out := make([]dpkmsclient.Profile, len(names))
	for i, n := range names {
		out[i] = dpkmsclient.Profile{Slug: n}
	}
	return out
}

// create on a running instance's config reloads it and reports the
// change applied once the instance serves it.
func TestDpkmsProfileCreateReportsApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{serve: func(reloaded bool) ([]dpkmsclient.Profile, error) {
		if reloaded {
			return slugs("ops", "growth"), nil
		}
		return slugs("ops"), nil
	}}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	want := fmt.Sprintf("applied to the running instance (pid %d, port %d)", os.Getpid(), applyTestPort)
	if !strings.Contains(out, "Created profile: growth") || !strings.Contains(out, want) {
		t.Errorf("output = %q; want the created line and %q", out, want)
	}
	if got := f.reloads(); len(got) != 1 || got[0] != os.Getpid() {
		t.Errorf("reloads sent to %v, want [%d]", got, os.Getpid())
	}
}

func TestDpkmsProfileRmReportsApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n    growth: {}\n")
	f := &fakeInstance{serve: func(reloaded bool) ([]dpkmsclient.Profile, error) {
		if reloaded {
			return slugs("growth"), nil
		}
		return slugs("ops", "growth"), nil
	}}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "rm", "ops")
	if err != nil || !strings.Contains(out, "applied to the running instance") {
		t.Fatalf("rm: err = %v; output = %q", err, out)
	}
}

func TestDpkmsProfileSchemaEditReportsApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{serve: func(reloaded bool) ([]dpkmsclient.Profile, error) {
		p := dpkmsclient.Profile{Slug: "ops"}
		if reloaded {
			p.Schema.Version = 1
		}
		return []dpkmsclient.Profile{p}, nil
	}}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "schema", "add-type", "ops", "decision")
	if err != nil || !strings.Contains(out, "applied to the running instance") {
		t.Fatalf("add-type: err = %v; output = %q", err, out)
	}
}

// An instance that keeps serving the old profiles refused the reload:
// the file is written, the command fails.
func TestDpkmsProfileCreateReportsRefusedReload(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{serve: func(bool) ([]dpkmsclient.Profile, error) { return slugs("ops"), nil }}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err == nil || !strings.Contains(err.Error(), "written, not applied") {
		t.Fatalf("err = %v; output = %q; want the not-applied error", err, out)
	}
	if !strings.Contains(readConfig(t, path), "growth") {
		t.Error("the file was not written")
	}
}

// An instance that cannot be read after the signal leaves the outcome
// unknown: reported, not failed.
func TestDpkmsProfileCreateReportsUnconfirmed(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{serve: func(bool) ([]dpkmsclient.Profile, error) { return nil, errors.New("connection refused") }}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if !strings.Contains(out, "reload sent, not confirmed: connection refused") {
		t.Errorf("output = %q", out)
	}
}

// A running instance that reads another config file is left alone:
// the edit applies when an instance reading this one starts.
func TestDpkmsProfileCreateOtherInstanceConfig(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	other := profileConfig(t, "")
	f := &fakeInstance{serve: func(bool) ([]dpkmsclient.Profile, error) { return nil, nil }}
	installInstance(t, other, f)

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	want := "no running dpkms instance reads " + path + "; applies at next start"
	if !strings.Contains(out, want) {
		t.Errorf("output = %q; want %q", out, want)
	}
	if n := len(f.reloads()); n != 0 {
		t.Errorf("sent %d reload(s) to an instance reading another file", n)
	}
}
