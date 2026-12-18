package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
)

// cascadeFiles sets up the cascade a dpkms run without --config
// loads: the user file (the one profile commands write) under a fresh
// XDG_CONFIG_HOME, and a project file found from the working directory,
// a project under a fresh HOME. It returns both paths.
func cascadeFiles(t *testing.T, user, project string) (userPath, projectPath string) {
	t.Helper()
	home := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	userPath = config.GetConfigPath(binName)
	if err := os.MkdirAll(filepath.Dir(userPath), 0o700); err != nil {
		t.Fatal(err)
	}
	// Keep the run off any real server, as the test user config does.
	closed := "server:\n  urls:\n    - " + testguard.ClosedServerURL + "\n"
	if err := os.WriteFile(userPath, []byte(closed+user), 0o600); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(home, "proj")
	projectPath = filepath.Join(proj, ".contexthelp", binName+".yaml")
	if err := os.MkdirAll(filepath.Dir(projectPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projectPath, []byte(project), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(proj)
	return userPath, projectPath
}

// --default in the user file while the project file marks another
// profile default: true would make the merged config unloadable. edit
// and create refuse it (exit 4), name the project file and write
// nothing; the instance's profiles still list afterwards.
func TestDpkmsProfileDefaultAcrossFiles(t *testing.T) {
	userPath, projectPath := cascadeFiles(t,
		"profile:\n  profiles:\n    y:\n      description: Y\n",
		"profile:\n  profiles:\n    z:\n      default: true\n")
	before := readConfig(t, userPath)

	_, err := executeCommand("profile", "edit", "y", "--default")
	oe := profileExit(t, "edit --default", err, output.ExitConflict)
	if !strings.Contains(oe.Message, projectPath) {
		t.Errorf("message %q does not name %s", oe.Message, projectPath)
	}
	_, err = executeCommand("profile", "create", "w", "--default")
	profileExit(t, "create --default", err, output.ExitConflict)
	if readConfig(t, userPath) != before {
		t.Fatal("a refused edit changed the user file")
	}

	out, err := executeCommand("profile", "list")
	if err != nil || !strings.Contains(out, "* z") {
		t.Errorf("list after the refusals: %v\n%s", err, out)
	}
}

// A project file setting profile.default decides the default: --default
// or --default=false in the user file would report a change that does
// not take effect, so both are refused (exit 4), naming the project
// file.
func TestDpkmsProfileDefaultShadowed(t *testing.T) {
	userPath, projectPath := cascadeFiles(t,
		"profile:\n  profiles:\n    x: {}\n    y: {}\n",
		"profile:\n  default: x\n")
	before := readConfig(t, userPath)
	for _, args := range [][]string{{"y", "--default"}, {"x", "--default=false"}} {
		_, err := executeCommand(append([]string{"profile", "edit"}, args...)...)
		oe := profileExit(t, "edit "+strings.Join(args, " "), err, output.ExitConflict)
		if !strings.Contains(oe.Message, projectPath) {
			t.Errorf("edit %v: message %q does not name %s", args, oe.Message, projectPath)
		}
	}
	if readConfig(t, userPath) != before {
		t.Fatal("a refused edit changed the user file")
	}
}

// create and edit say the cascade check reads the project file of the
// current directory, which may not be the instance's.
func TestDpkmsProfileCascadeHelp(t *testing.T) {
	for _, c := range []*cobra.Command{dpkmsProfileCreateCmd, dpkmsProfileEditCmd} {
		long := strings.Join(strings.Fields(c.Long), " ")
		if !strings.Contains(long, "the project file found from the current directory") {
			t.Errorf("%s help does not say the check reads the current directory's project file:\n%s", c.Name(), c.Long)
		}
	}
}
