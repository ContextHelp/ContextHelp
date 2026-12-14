package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// Ports recorded in the throwaway pidfiles. Nothing binds them: the
// reload signal is a stub that writes the instance's reload state.
const (
	reloadTestPort  = 47641
	reloadOtherPort = 47642
)

// reloadRig is a run dir with instance entries and a reload signal stub
// that answers for each pid with the outcome set for it.
type reloadRig struct {
	runDir   string
	mu       sync.Mutex
	signaled []int
	answer   map[int]func() pidfile.ReloadState // by port
	ports    map[int]int                        // pid -> port
}

func newReloadRig(t *testing.T) *reloadRig {
	t.Helper()
	return &reloadRig{runDir: t.TempDir(), answer: map[int]func() pidfile.ReloadState{}, ports: map[int]int{}}
}

// instance records a running instance (this test process, which is
// alive) on port reading configPath. reloads tells whether it records
// reload state, as a build that reloads its config does.
func (r *reloadRig) instance(t *testing.T, port int, configPath string, reloads bool) {
	t.Helper()
	pid := os.Getpid()
	if err := pidfile.Write(r.runDir, pidfile.Info{PID: pid, Port: port, ConfigPath: configPath}); err != nil {
		t.Fatal(err)
	}
	r.ports[pid] = port
	if reloads {
		if err := pidfile.WriteReload(r.runDir, port, pidfile.ReloadState{PID: pid, Seq: 4, Outcome: pidfile.ReloadWatching}); err != nil {
			t.Fatal(err)
		}
	}
}

// answers makes the instance on port record next state on a signal.
func (r *reloadRig) answers(port int, outcome, reason string, sections ...string) {
	r.answer[port] = func() pidfile.ReloadState {
		return pidfile.ReloadState{PID: os.Getpid(), Seq: 5, Outcome: outcome, Reason: reason, Sections: sections}
	}
}

func (r *reloadRig) signal(t *testing.T) func(int) error {
	return func(pid int) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.signaled = append(r.signaled, pid)
		for port, next := range r.answer {
			if err := pidfile.WriteReload(r.runDir, port, next()); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
}

func (r *reloadRig) sent() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.signaled)
}

func (r *reloadRig) request(t *testing.T, configPath string) ReloadRequest {
	return ReloadRequest{
		RunDir:            r.runDir,
		ConfigPath:        configPath,
		DefaultConfigPath: filepath.Join(r.runDir, "default.yaml"),
		UID:               os.Getuid(),
		Signal:            r.signal(t),
		Wait:              300 * time.Millisecond,
	}
}

func onlyInstance(t *testing.T, rep ReloadReport) InstanceReload {
	t.Helper()
	if len(rep.Instances) != 1 {
		t.Fatalf("instances = %+v, want one", rep.Instances)
	}
	return rep.Instances[0]
}

// A reload the instance applied is reported applied, with the sections
// it changed, read from the instance's own record.
func TestReloadInstancesApplied(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)
	rig.answers(reloadTestPort, pidfile.ReloadApplied, "", "profile.profiles")

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	got := onlyInstance(t, rep)
	if got.State != ReloadApplied || !got.ProfilesChanged() || got.Port != reloadTestPort || got.PID != os.Getpid() {
		t.Errorf("got %+v, want applied with a profile change", got)
	}
}

// A reload that changed nothing is still an observed, applied reload,
// reported as changing no profile.
func TestReloadInstancesAppliedNoChange(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)
	rig.answers(reloadTestPort, pidfile.ReloadApplied, "")

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyInstance(t, rep); got.State != ReloadApplied || got.ProfilesChanged() {
		t.Errorf("got %+v, want applied, no profile change", got)
	}
}

// A refused reload is reported with the kit's reason and the offending
// sections the instance recorded.
func TestReloadInstancesRefused(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)
	rig.answers(reloadTestPort, pidfile.ReloadRefused, "immutable_changed", "server.port")

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	got := onlyInstance(t, rep)
	if got.State != ReloadRefused || got.Reason != "immutable_changed" || len(got.Sections) != 1 || got.Sections[0] != "server.port" {
		t.Errorf("got %+v, want refused, immutable_changed, server.port", got)
	}
	if msg := got.Refusal(); msg != "restart needed: server.port changed (only the profile section reloads)" {
		t.Errorf("refusal = %q", msg)
	}
}

// A reload the profile rules refused is reported with the rule the
// instance recorded.
func TestReloadInstancesRefusedRule(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)
	rig.answer[reloadTestPort] = func() pidfile.ReloadState {
		return pidfile.ReloadState{PID: os.Getpid(), Seq: 5, Outcome: pidfile.ReloadRefused, Reason: "validation_error", Rule: "invalid profile name"}
	}

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	got := onlyInstance(t, rep)
	if got.Rule != "invalid profile name" {
		t.Errorf("got %+v, want the recorded rule", got)
	}
	if msg := got.Refusal(); msg != "profile section invalid (invalid profile name)" {
		t.Errorf("refusal = %q", msg)
	}
}

// No outcome recorded within the wait is reported as not confirmed,
// never as refused.
func TestReloadInstancesUnconfirmed(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyInstance(t, rep); got.State != ReloadUnconfirmed {
		t.Errorf("got %+v, want unconfirmed", got)
	}
	if rig.sent() != 1 {
		t.Errorf("signals sent = %d, want 1", rig.sent())
	}
}

// An instance that records no reload state was started by a build that
// does not reload its config, where the reload signal restarted the
// process: it is reported, never signaled.
func TestReloadInstancesOlderBuildNotSignaled(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, false)

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyInstance(t, rep); got.State != ReloadUnsupported {
		t.Errorf("got %+v, want unsupported", got)
	}
	if rig.sent() != 0 {
		t.Errorf("signaled an instance that does not reload")
	}
}

// Reload state left by an earlier process on the port is not this
// instance's: the instance counts as not reloading.
func TestReloadInstancesForeignStateIgnored(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, false)
	if err := pidfile.WriteReload(rig.runDir, reloadTestPort, pidfile.ReloadState{PID: os.Getpid() + 1, Outcome: pidfile.ReloadWatching}); err != nil {
		t.Fatal(err)
	}

	rep, err := ReloadInstances(context.Background(), rig.request(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyInstance(t, rep); got.State != ReloadUnsupported || rig.sent() != 0 {
		t.Errorf("got %+v after %d signal(s), want unsupported and none", got, rig.sent())
	}
}

// A config file named through a symlink is the file it points at: the
// instance reading it is selected whichever side names the link.
func TestReloadInstancesConfigThroughSymlink(t *testing.T) {
	for _, viaLink := range []string{"request", "instance"} {
		t.Run(viaLink, func(t *testing.T) {
			rig := newReloadRig(t)
			real := filepath.Join(t.TempDir(), "dpkms.yaml")
			if err := os.WriteFile(real, []byte("profile: {}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(t.TempDir(), "linked.yaml")
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			recorded, asked := real, link
			if viaLink == "instance" {
				recorded, asked = link, real
			}
			rig.instance(t, reloadTestPort, recorded, true)
			rig.answers(reloadTestPort, pidfile.ReloadApplied, "", "profile.profiles")

			rep, err := ReloadInstances(context.Background(), rig.request(t, asked))
			if err != nil {
				t.Fatal(err)
			}
			if got := onlyInstance(t, rep); got.State != ReloadApplied {
				t.Errorf("got %+v, want the instance reading the linked file applied", got)
			}
		})
	}
}

// Only instances reading the file are reloaded; none is an empty
// report, not an error.
func TestReloadInstancesOtherFileLeftAlone(t *testing.T) {
	rig := newReloadRig(t)
	rig.instance(t, reloadTestPort, filepath.Join(rig.runDir, "other.yaml"), true)

	rep, err := ReloadInstances(context.Background(), rig.request(t, filepath.Join(rig.runDir, "dpkms.yaml")))
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Instances) != 0 || rig.sent() != 0 {
		t.Errorf("report %+v after %d signal(s), want none", rep, rig.sent())
	}
}

// An instance started without -c reads the default file: it matches
// that file when its pidfile is the caller's.
func TestReloadInstancesDefaultConfigOwnInstance(t *testing.T) {
	rig := newReloadRig(t)
	req := rig.request(t, "")
	req.ConfigPath = req.DefaultConfigPath
	rig.instance(t, reloadTestPort, "", true)
	rig.answers(reloadTestPort, pidfile.ReloadApplied, "")

	rep, err := ReloadInstances(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyInstance(t, rep); got.State != ReloadApplied {
		t.Errorf("got %+v, want applied", got)
	}
}

// Another user's instance started without -c reads that user's default
// file, not the caller's: it does not match, and is never signaled.
func TestReloadInstancesDefaultConfigOtherUserSkipped(t *testing.T) {
	rig := newReloadRig(t)
	req := rig.request(t, "")
	req.ConfigPath = req.DefaultConfigPath
	req.UID = os.Getuid() + 1 // the pidfile below is owned by another uid than the caller's
	rig.instance(t, reloadTestPort, "", true)

	if _, ok := pidfile.Owner(rig.runDir, reloadTestPort); !ok {
		t.Skip("pidfile owner not reported on this platform")
	}
	rep, err := ReloadInstances(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Instances) != 0 || rig.sent() != 0 {
		t.Errorf("report %+v after %d signal(s), want another user's instance skipped", rep, rig.sent())
	}
}

// --port picks the instance on that port, whatever file it reads.
func TestReloadInstancesByPort(t *testing.T) {
	rig := newReloadRig(t)
	rig.instance(t, reloadOtherPort, filepath.Join(rig.runDir, "other.yaml"), true)
	rig.answers(reloadOtherPort, pidfile.ReloadApplied, "")
	req := rig.request(t, filepath.Join(rig.runDir, "dpkms.yaml"))
	req.Port = reloadOtherPort

	rep, err := ReloadInstances(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := onlyInstance(t, rep); got.Port != reloadOtherPort || got.State != ReloadApplied {
		t.Errorf("got %+v, want the instance on port %d applied", got, reloadOtherPort)
	}
}

// A platform without a reload signal reports it; nothing is waited for.
func TestReloadInstancesNoSignal(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)
	req := rig.request(t, path)
	req.Signal = func(int) error { return ErrNoReloadSignal }

	rep, err := ReloadInstances(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.NoSignal {
		t.Errorf("report %+v, want NoSignal", rep)
	}
}

// A signal that fails is an error naming the pid.
func TestReloadInstancesSignalError(t *testing.T) {
	rig := newReloadRig(t)
	path := filepath.Join(rig.runDir, "dpkms.yaml")
	rig.instance(t, reloadTestPort, path, true)
	req := rig.request(t, path)
	req.Signal = func(int) error { return errors.New("operation not permitted") }

	if _, err := ReloadInstances(context.Background(), req); err == nil {
		t.Fatal("want the signal error")
	}
}

// Each kit reason reads as a sentence; the reason a newer kit adds
// still names itself.
func TestInstanceReloadRefusal(t *testing.T) {
	for reason, want := range map[string]string{
		"validation_error": "the config does not validate (see the instance log)",
		"load_error":       "the config does not load (see the instance log)",
		"finalize_error":   "the config does not resolve (see the instance log)",
		"aborted":          "the reload aborted (see the instance log)",
		"something_new":    "something_new (see the instance log)",
	} {
		if got := (InstanceReload{State: ReloadRefused, Reason: reason}).Refusal(); got != want {
			t.Errorf("%s: %q, want %q", reason, got, want)
		}
	}
}
