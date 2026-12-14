package cmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// profileConfig writes an instance config holding body and returns its
// path.
func profileConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dpkms.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func readConfig(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// runProfile runs `dpkms -c path <args>` and fails the test if any
// request reaches an in-process instance: the commands edit the file,
// they never call a server.
func runProfile(t *testing.T, path string, args ...string) (string, error) {
	t.Helper()
	before := len(dpkmstest.RouteHits())
	out, err := executeCommand(append([]string{"--config", path}, args...)...)
	if n := len(dpkmstest.RouteHits()); n != before {
		t.Errorf("dpkms %s made %d API request(s); profile commands edit the config file only", strings.Join(args, " "), n-before)
	}
	return out, err
}

const restartLine = "applies when dpkms restarts (dpkms reboot under a supervisor, or stop and start dpkms serve)"

func TestDpkmsProfileCreate(t *testing.T) {
	path := profileConfig(t, "# my instance\nprofile:\n  profiles:\n    ops:\n      description: Ops\n")

	out, err := runProfile(t, path, "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Created profile: growth") || !strings.Contains(out, restartLine) {
		t.Errorf("output = %q; want the created line and the restart line", out)
	}
	got := readConfig(t, path)
	for _, want := range []string{"# my instance", "description: Ops", "growth:\n      description: Profile for growth"} {
		if !strings.Contains(got, want) {
			t.Errorf("config lacks %q:\n%s", want, got)
		}
	}

	before := got
	_, err = runProfile(t, path, "profile", "create", "ops")
	var oe *output.Error
	if !errors.As(err, &oe) || oe.ExitCode != output.ExitConflict {
		t.Fatalf("create existing: err = %v; want CONFLICT (exit 4)", err)
	}
	if readConfig(t, path) != before {
		t.Error("a refused create changed the file")
	}
}

func TestDpkmsProfileCreateJSON(t *testing.T) {
	path := profileConfig(t, "server:\n  access: private\n")
	out, err := runProfile(t, path, "--format", "json", "profile", "create", "growth")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got["name"] != "growth" || got["created"] != true || got["applies"] != "restart" {
		t.Errorf("json = %v", got)
	}
}

func TestDpkmsProfileRm(t *testing.T) {
	path := profileConfig(t, "profile:\n  default: ops\n  profiles:\n    ops:\n      description: Ops\n    growth: {}\n")

	out, err := runProfile(t, path, "profile", "rm", "ops")
	if err != nil {
		t.Fatalf("rm: %v\n%s", err, out)
	}
	if !strings.Contains(out, "Removed profile: ops") || !strings.Contains(out, restartLine) {
		t.Errorf("output = %q", out)
	}
	got := readConfig(t, path)
	if strings.Contains(got, "ops") || !strings.Contains(got, `default: ""`) || !strings.Contains(got, "growth") {
		t.Errorf("config after rm:\n%s", got)
	}

	_, err = runProfile(t, path, "profile", "rm", "absent")
	var oe *output.Error
	if !errors.As(err, &oe) || oe.ExitCode != output.ExitNotFound {
		t.Fatalf("rm absent: err = %v; want NOT_FOUND (exit 3)", err)
	}
}

// rm and the schema remove verbs are destructive: they carry kit's
// typed-token gate.
func TestDpkmsProfileDestructiveVerbsNeedToken(t *testing.T) {
	for _, c := range []*cobra.Command{dpkmsProfileRmCmd, dpkmsSchemaRemoveTypeCmd, dpkmsSchemaRemoveTopicCmd} {
		if c.Annotations["kit/destructive-token"] == "" {
			t.Errorf("dpkms profile %s has no destructive-token gate", c.CommandPath())
		}
	}
}

func TestDpkmsProfileSchemaEdits(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops:\n      description: Ops\n")

	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{"add-type", "ops", "Decision"}, `Added entity type "decision" to profile "ops" (v1)`},
		{[]string{"add-topic", "ops", "Security"}, `Added topic "security" to profile "ops" (v2)`},
		{[]string{"add-rule", "ops", "(?i)deploy", "task"}, `Added classification rule "(?i)deploy" -> "task" to profile "ops" (v3)`},
		{[]string{"remove-topic", "ops", "security"}, `Removed topic "security" from profile "ops" (v4)`},
		{[]string{"remove-type", "ops", "decision"}, `Removed entity type "decision" from profile "ops" (v5)`},
	} {
		out, err := runProfile(t, path, append([]string{"profile", "schema"}, step.args...)...)
		if err != nil {
			t.Fatalf("schema %v: %v\n%s", step.args, err, out)
		}
		if !strings.Contains(out, step.want) || !strings.Contains(out, restartLine) {
			t.Errorf("schema %v: output = %q; want %q and the restart line", step.args, out, step.want)
		}
	}
	got := readConfig(t, path)
	for _, want := range []string{"version: 5", "pattern: (?i)deploy", "type: task"} {
		if !strings.Contains(got, want) {
			t.Errorf("config lacks %q:\n%s", want, got)
		}
	}

	if _, err := runProfile(t, path, "profile", "schema", "add-rule", "ops", "(", "task"); err == nil {
		t.Error("an invalid regex was accepted")
	}
	if _, err := runProfile(t, path, "profile", "schema", "add-type", "absent", "x"); err == nil {
		t.Error("a schema edit of an absent profile succeeded")
	}
}

// Run as a user other than the config file's owner, every write is
// refused with exit 5 and one line naming the owner; the file is
// unchanged.
func TestDpkmsProfileRefusesForeignConfigOwner(t *testing.T) {
	path := profileConfig(t, "profile:\n  profiles:\n    ops: {}\n")
	before := readConfig(t, path)
	prevOwner, prevEUID := configFileOwner, effectiveUID
	t.Cleanup(func() { configFileOwner, effectiveUID = prevOwner, prevEUID })
	configFileOwner = func(string) (int, string, bool, error) { return 501, "alice", true, nil }
	effectiveUID = func() int { return 0 }

	for _, args := range [][]string{
		{"profile", "create", "growth"},
		{"profile", "rm", "ops"},
		{"profile", "schema", "add-type", "ops", "decision"},
	} {
		out, err := runProfile(t, path, args...)
		var oe *output.Error
		if !errors.As(err, &oe) || oe.ExitCode != output.ExitUnauthorized {
			t.Fatalf("%v: err = %v; want exit 5", args, err)
		}
		if msg := oe.Message; !strings.Contains(msg, "alice") || strings.Contains(msg, "\n") {
			t.Errorf("%v: message %q; want one line naming the owner", args, msg)
		}
		if readConfig(t, path) != before {
			t.Fatalf("%v changed the file (output %q)", args, out)
		}
	}
}
