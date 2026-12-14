package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// applyTestPort is the port recorded in the throwaway pidfile. Nothing
// binds it: the reload signal is stubbed.
const applyTestPort = 47621

// fakeInstance stands in for a running dpkms: a pidfile and reload
// state in the test's run dir, and a reload stub that records the pid
// it was sent to and then records answer (nil: no outcome, as an
// instance still reloading) as the instance's next reload outcome.
type fakeInstance struct {
	mu       sync.Mutex
	runDir   string
	signaled []int
	seq      int64
	answer   *pidfile.ReloadState
	// noReload: the instance records no reload state, as a build
	// from before config reload.
	noReload bool
}

func (f *fakeInstance) reloads() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.signaled...)
}

func applied(sections ...string) *pidfile.ReloadState {
	return &pidfile.ReloadState{Outcome: pidfile.ReloadApplied, Sections: sections}
}

func refused(reason string, sections ...string) *pidfile.ReloadState {
	return &pidfile.ReloadState{Outcome: pidfile.ReloadRefused, Reason: reason, Sections: sections}
}

// installInstance records an instance reading configPath on
// applyTestPort and swaps the reload seams for f.
func installInstance(t *testing.T, configPath string, f *fakeInstance) {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv(config.EnvDataDir, dataDir)
	runDir, err := config.RunDir(dataDir)
	if err != nil {
		t.Fatalf("run dir: %v", err)
	}
	f.runDir = runDir
	if err := pidfile.Write(runDir, pidfile.Info{PID: os.Getpid(), Port: applyTestPort, ConfigPath: configPath}); err != nil {
		t.Fatalf("pidfile: %v", err)
	}
	if !f.noReload {
		f.seq = 7
		if err := pidfile.WriteReload(runDir, applyTestPort, pidfile.ReloadState{PID: os.Getpid(), Seq: f.seq, Outcome: pidfile.ReloadWatching}); err != nil {
			t.Fatalf("reload state: %v", err)
		}
	}
	t.Cleanup(func() {
		_ = pidfile.Remove(runDir, applyTestPort)
		_ = pidfile.RemoveReload(runDir, applyTestPort)
	})

	prevReload, prevWait := reloadInstance, applyWait
	t.Cleanup(func() { reloadInstance, applyWait = prevReload, prevWait })
	applyWait = 300 * time.Millisecond
	reloadInstance = func(pid int) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.signaled = append(f.signaled, pid)
		if f.answer == nil {
			return nil
		}
		f.seq++
		next := *f.answer
		next.PID, next.Seq = os.Getpid(), f.seq
		return pidfile.WriteReload(f.runDir, applyTestPort, next)
	}
}

func appliedLine() string {
	return fmt.Sprintf("applied to the running instance (pid %d, port %d)", os.Getpid(), applyTestPort)
}

// create on a running instance's config reloads it and reports the
// change applied once the instance records the reload.
func TestDpkmsProfileCreateReportsApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{answer: applied("profile.profiles")}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Created profile: growth\n"+appliedLine()+"\n") {
		t.Errorf("output = %q; want the created line and %q", out, appliedLine())
	}
	if got := f.reloads(); len(got) != 1 || got[0] != os.Getpid() {
		t.Errorf("reloads sent to %v, want [%d]", got, os.Getpid())
	}
}

func TestDpkmsProfileRmReportsApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n    growth: {}\n")
	installInstance(t, path, &fakeInstance{answer: applied("profile.profiles")})

	out, err := runProfile(t, path, "profile", "rm", "ops")
	if err != nil || !strings.Contains(out, appliedLine()+"\n") {
		t.Fatalf("rm: err = %v; output = %q", err, out)
	}
}

// rm of a name the running instance does not serve (here one the name
// rule rejects, which no instance ever serves): the reload is observed
// and changes no profile there, and the report says so instead of
// claiming the removal reached the instance.
func TestDpkmsProfileRmUnservedNameReportsNoChange(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n    Bad Name: {}\n")
	installInstance(t, path, &fakeInstance{answer: applied()})

	out, err := runProfile(t, path, "profile", "rm", "Bad Name")
	if err != nil {
		t.Fatalf("rm: %v\n%s", err, out)
	}
	want := fmt.Sprintf("applied to the running instance (pid %d, port %d; it did not serve Bad Name)", os.Getpid(), applyTestPort)
	if !strings.Contains(out, want) {
		t.Errorf("output = %q; want %q", out, want)
	}

	path = profileConfig(t, "profile:\n  profiles:\n    ops: {}\n    Bad Name: {}\n")
	installInstance(t, path, &fakeInstance{answer: applied()})
	out, err = runProfile(t, path, "--format", "json", "profile", "rm", "Bad Name")
	if err != nil {
		t.Fatalf("rm --format json: %v\n%s", err, out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if doc["applies"] != "applied" || doc["profiles_changed"] != false {
		t.Errorf("doc = %v; want applies applied, profiles_changed false", doc)
	}
}

// rm of a name the instance does not serve, when the reload is then
// refused (the file also changed outside the profile section): the
// command fails with the instance's reason, never reports applied.
func TestDpkmsProfileRmUnservedNameRefusedReload(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n    Bad Name: {}\n")
	installInstance(t, path, &fakeInstance{answer: refused("immutable_changed", "server.port")})

	out, err := runProfile(t, path, "profile", "rm", "Bad Name")
	if err == nil {
		t.Fatalf("rm succeeded: %q; want the refused reload", out)
	}
	want := "written, not applied: the running instance (pid " + fmt.Sprint(os.Getpid()) +
		", port 47621) refused the reload: restart needed: server.port changed"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v; want %q", err, want)
	}
	if strings.Contains(out, "applied to the running instance") {
		t.Errorf("output = %q claims applied", out)
	}
	if code := exitCodeOf(err); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

// rm of a name the instance does not serve, when the instance records
// no outcome: not confirmed, never applied.
func TestDpkmsProfileRmUnservedNameUnconfirmed(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n    Bad Name: {}\n")
	installInstance(t, path, &fakeInstance{})

	out, err := runProfile(t, path, "profile", "rm", "Bad Name")
	if err != nil {
		t.Fatalf("rm: %v\n%s", err, out)
	}
	if strings.Contains(out, "applied to the running instance") || !strings.Contains(out, "not confirmed within 300ms") {
		t.Errorf("output = %q; want not confirmed, not applied", out)
	}
}

func TestDpkmsProfileSchemaEditReportsApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	installInstance(t, path, &fakeInstance{answer: applied("profile.profiles")})

	out, err := runProfile(t, path, "profile", "schema", "add-type", "ops", "decision")
	if err != nil || !strings.Contains(out, appliedLine()+"\n") {
		t.Fatalf("add-type: err = %v; output = %q", err, out)
	}
}

// A refused reload is read from the instance's record, with its reason:
// the file is written, the command fails.
func TestDpkmsProfileCreateReportsRefusedReload(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	installInstance(t, path, &fakeInstance{answer: refused("validation_error")})

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err == nil || !strings.Contains(err.Error(), "written, not applied") ||
		!strings.Contains(err.Error(), "refused the reload: the config does not validate (see the instance log)") {
		t.Fatalf("err = %v; output = %q; want the refused reload with its reason", err, out)
	}
	if !strings.Contains(readConfig(t, path), "growth") {
		t.Error("the file was not written")
	}
}

// An instance that records no outcome within the wait leaves it
// unknown: reported as not confirmed within the wait, not failed and
// not called refused.
func TestDpkmsProfileCreateReportsUnconfirmed(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	installInstance(t, path, &fakeInstance{})

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if !strings.Contains(out, "not confirmed within 300ms (it may still be reloading; see its log)") || strings.Contains(out, "refused") {
		t.Errorf("output = %q", out)
	}
}

// An instance started by a build that does not reload its config (no
// reload state beside its pidfile) is never sent the reload signal,
// which restarted such a build: the command fails with what to do.
func TestDpkmsProfileCreateOlderInstanceNotSignaled(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{noReload: true}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err == nil || !strings.Contains(err.Error(), "started by an older dpkms that does not reload its config") {
		t.Fatalf("err = %v; output = %q; want the older-instance error", err, out)
	}
	if code := exitCodeOf(err); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if n := len(f.reloads()); n != 0 {
		t.Errorf("sent %d reload signal(s) to an instance that does not reload", n)
	}
}

// A running instance that reads another config file is left alone:
// the edit applies when an instance reading this one starts.
func TestDpkmsProfileCreateOtherInstanceConfig(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	other := profileConfig(t, "")
	f := &fakeInstance{answer: applied()}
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
