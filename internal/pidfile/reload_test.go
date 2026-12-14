package pidfile

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A reload state written for a port reads back as written, and Remove
// of it leaves no file.
func TestReloadStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := ReloadState{PID: 42, Seq: 3, Outcome: ReloadRefused, Reason: "immutable_changed", Sections: []string{"server.port"}}
	if err := WriteReload(dir, testPort, want); err != nil {
		t.Fatal(err)
	}
	got, err := ReadReload(dir, testPort)
	if err != nil {
		t.Fatal(err)
	}
	if got.PID != want.PID || got.Seq != want.Seq || got.Outcome != want.Outcome || got.Reason != want.Reason ||
		!slices.Equal(got.Sections, want.Sections) {
		t.Errorf("read %+v, want %+v", got, want)
	}
	fi, err := os.Stat(filepath.Join(dir, "47631.reload"))
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode %v, want 0600", perm)
	}
	if err := RemoveReload(dir, testPort); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadReload(dir, testPort); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("read after remove: %v, want not exist", err)
	}
}

// An instance that writes no reload state (a build from before config
// reload) reads as not existing, so callers can tell it apart.
func TestReadReloadMissing(t *testing.T) {
	if _, err := ReadReload(t.TempDir(), testPort); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want not exist", err)
	}
}

// Scan prunes a dead instance's reload state together with its
// pidfile, so a later instance on the port never reads it as its own.
func TestScanPrunesStaleReloadState(t *testing.T) {
	dir := t.TempDir()
	dead := deadPID(t)
	if err := Write(dir, Info{PID: dead, Port: testPort, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := WriteReload(dir, testPort, ReloadState{PID: dead, Outcome: ReloadWatching}); err != nil {
		t.Fatal(err)
	}
	if _, err := Scan(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadReload(dir, testPort); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("reload state of a dead instance survived the scan: %v", err)
	}
}

// Owner reports the uid owning a port's pidfile: this process's for a
// file it wrote.
func TestOwner(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, Info{PID: os.Getpid(), Port: testPort}); err != nil {
		t.Fatal(err)
	}
	uid, ok := Owner(dir, testPort)
	if !ok {
		t.Skip("owner not reported on this platform")
	}
	if uid != os.Getuid() {
		t.Errorf("owner uid %d, want %d", uid, os.Getuid())
	}
	if _, ok := Owner(dir, testOtherPort); ok {
		t.Error("owner reported for a port with no pidfile")
	}
}

// deadPID is the pid of a child that has already exited.
func deadPID(t *testing.T) int {
	t.Helper()
	child := exec.Command("true")
	if err := child.Run(); err != nil {
		t.Fatalf("run child: %v", err)
	}
	return child.Process.Pid
}
