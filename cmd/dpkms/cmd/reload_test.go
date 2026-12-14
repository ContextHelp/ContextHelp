package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	kitcli "hop.top/kit/go/console/cli"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
)

// exitCodeOf is the exit code dpkms ends with for err: its envelope's,
// else its class's, else the fallback.
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var oe *output.Error
	if errors.As(err, &oe) {
		return oe.ExitCode
	}
	if class, ok := classifyErr(err); ok {
		if code, ok := output.ExitCodeForClass(class); ok {
			return code
		}
	}
	return fallbackExitCode
}

func instanceLine() string {
	return fmt.Sprintf("the running instance (pid %d, port %d)", os.Getpid(), applyTestPort)
}

// reload after a hand edit asks the instance reading the config file to
// reload, and reports what it recorded: applied, with the sections that
// changed.
func TestDpkmsReloadApplied(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	f := &fakeInstance{answer: applied("profile.profiles")}
	installInstance(t, path, f)

	out, err := runProfile(t, path, "reload")
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, out)
	}
	want := "reloaded " + instanceLine() + ": changed profile.profiles"
	if !strings.Contains(out, want) {
		t.Errorf("output = %q; want %q", out, want)
	}
	if got := f.reloads(); len(got) != 1 || got[0] != os.Getpid() {
		t.Errorf("reloads sent to %v, want [%d]", got, os.Getpid())
	}
}

func TestDpkmsReloadAppliedNoChanges(t *testing.T) {
	path := profileConfig(t, "")
	installInstance(t, path, &fakeInstance{answer: applied()})

	out, err := runProfile(t, path, "reload")
	if err != nil || !strings.Contains(out, "reloaded "+instanceLine()+": no changes") {
		t.Fatalf("reload: err = %v; output = %q", err, out)
	}
}

// --format json carries the overall state and each instance's answer.
func TestDpkmsReloadJSON(t *testing.T) {
	path := profileConfig(t, "")
	installInstance(t, path, &fakeInstance{answer: applied("profile.default")})

	out, err := runProfile(t, path, "--format", "json", "reload")
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, out)
	}
	var doc struct {
		Config    string `json:"config"`
		Reload    string `json:"reload"`
		Instances []struct {
			PID      int      `json:"pid"`
			Port     int      `json:"port"`
			State    string   `json:"state"`
			Sections []string `json:"sections"`
		} `json:"instances"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if doc.Reload != "applied" || doc.Config != path || len(doc.Instances) != 1 ||
		doc.Instances[0].Port != applyTestPort || doc.Instances[0].State != "applied" ||
		len(doc.Instances[0].Sections) != 1 || doc.Instances[0].Sections[0] != "profile.default" {
		t.Errorf("doc = %+v", doc)
	}
}

// A refused reload fails (exit 1, as a profile command whose reload is
// refused) with the kit's reason; the instance keeps its config.
func TestDpkmsReloadRefused(t *testing.T) {
	path := profileConfig(t, "")
	installInstance(t, path, &fakeInstance{answer: refused("immutable_changed", "server.port", "server.workers")})

	out, err := runProfile(t, path, "reload")
	want := instanceLine() + " refused the reload: restart needed: server.port, server.workers changed " +
		"(only the profile section reloads); it keeps its current config"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v; output = %q; want %q", err, out, want)
	}
	if code := exitCodeOf(err); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
}

// No running instance reads the file: reported, exit 0, as a profile
// command with none running.
func TestDpkmsReloadNoInstance(t *testing.T) {
	path := profileConfig(t, "")
	other := profileConfig(t, "")
	f := &fakeInstance{answer: applied()}
	installInstance(t, other, f)

	out, err := runProfile(t, path, "reload")
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, out)
	}
	if want := "no running dpkms instance reads " + path + "; nothing to reload"; !strings.Contains(out, want) {
		t.Errorf("output = %q; want %q", out, want)
	}
	if n := len(f.reloads()); n != 0 {
		t.Errorf("sent %d reload(s) to an instance reading another file", n)
	}
}

// No outcome within the wait: not confirmed (stderr, exit 0), never
// called refused.
func TestDpkmsReloadUnconfirmed(t *testing.T) {
	path := profileConfig(t, "")
	installInstance(t, path, &fakeInstance{})

	out, err := runProfile(t, path, "reload")
	if err != nil {
		t.Fatalf("reload: %v\n%s", err, out)
	}
	if !strings.Contains(out, "reload sent to "+instanceLine()+", not confirmed within 300ms") || strings.Contains(out, "refused") {
		t.Errorf("output = %q", out)
	}
}

// An instance started by an older build is never signaled; the command
// fails (exit 1) with what to do.
func TestDpkmsReloadOlderInstanceNotSignaled(t *testing.T) {
	path := profileConfig(t, "")
	f := &fakeInstance{noReload: true}
	installInstance(t, path, f)

	_, err := runProfile(t, path, "reload")
	if err == nil || !strings.Contains(err.Error(), "started by an older dpkms that does not reload its config") {
		t.Fatalf("err = %v; want the older-instance error", err)
	}
	if code := exitCodeOf(err); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	if n := len(f.reloads()); n != 0 {
		t.Errorf("sent %d reload signal(s)", n)
	}
}

// --port reloads the instance on that port, whatever file it reads.
func TestDpkmsReloadByPort(t *testing.T) {
	path := profileConfig(t, "")
	other := profileConfig(t, "")
	f := &fakeInstance{answer: applied()}
	installInstance(t, other, f)

	out, err := runProfile(t, path, "reload", "--port", fmt.Sprint(applyTestPort))
	if err != nil || !strings.Contains(out, "reloaded "+instanceLine()) {
		t.Fatalf("reload --port: err = %v; output = %q", err, out)
	}
}

// --port naming no running instance fails as the other signal commands
// do (TRANSIENT, exit 6).
func TestDpkmsReloadByPortNoInstance(t *testing.T) {
	path := profileConfig(t, "")
	installInstance(t, path, &fakeInstance{answer: applied()})

	_, err := runProfile(t, path, "reload", "--port", "47699")
	if err == nil || !strings.Contains(err.Error(), "no running dpkms instance found on port 47699") {
		t.Fatalf("err = %v", err)
	}
	if code := exitCodeOf(err); code != output.ExitTransient {
		t.Errorf("exit %d, want %d", code, output.ExitTransient)
	}
}

// The help says what reloads, what needs a restart, and the outcomes.
func TestDpkmsReloadHelp(t *testing.T) {
	for _, want := range []string{"SIGHUP", "profile section", "restart", "exit 1", "dpkms reboot"} {
		if !strings.Contains(reloadCmd.Long, want) {
			t.Errorf("reload help lacks %q", want)
		}
	}
	if se, ok := kitcli.GetSideEffect(reloadCmd); !ok || se != cliconv.SideEffectWrite {
		t.Errorf("reload side effect = %q, %v; want write", se, ok)
	}
}
