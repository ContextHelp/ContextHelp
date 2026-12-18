package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// Seams for asking a running instance to reload; tests swap them for a
// stub instance.
var (
	// reloadInstance asks the process pid to reload its config.
	reloadInstance = sendReloadSignal
	// applyWait bounds the wait for an instance to record its reload
	// outcome.
	applyWait = 2 * time.Second
)

// How an edit reached the running instance, as reported under
// "applies" in --format json; unchanged is an edit that wrote nothing,
// so no instance was asked to reload.
const (
	appliesNow         = "applied"
	appliesNextStart   = "next_start"
	appliesUnconfirmed = "unconfirmed"
	appliesUnchanged   = "unchanged"
)

// profileApply is the outcome of applying an edit: state is one of the
// applies* values, line the sentence the operator reads, and
// profilesChanged (applied only) whether the reload changed a profile
// on the instance.
type profileApply struct {
	state           string
	line            string
	profilesChanged bool
}

// reloadRequest selects the running instances reading path (port 0) or
// the one on port, for a reload through the reload seams.
func reloadRequest(path string, port int) (service.ReloadRequest, error) {
	runDir, err := config.RunDirPath(dataDir())
	if err != nil {
		return service.ReloadRequest{}, fmt.Errorf("run dir: %w", err)
	}
	return service.ReloadRequest{
		RunDir:            runDir,
		ConfigPath:        path,
		DefaultConfigPath: config.GetConfigPath(binName),
		Port:              port,
		UID:               os.Getuid(),
		Signal:            reloadInstance,
		Wait:              applyWait,
	}, nil
}

// instanceLabel names an instance in a report line.
func instanceLabel(r service.InstanceReload) string {
	return fmt.Sprintf("pid %d, port %d", r.PID, r.Port)
}

// notReloadingError is the refusal for an instance started by a build
// that does not reload its config.
func notReloadingError(prefix string, r service.InstanceReload) error {
	return fmt.Errorf("%sthe running instance (%s) was started by an older dpkms that does not reload its config; "+
		"stop it (dpkms shutdown) and start it again", prefix, instanceLabel(r))
}

// unconfirmedLine is the report for an instance that recorded no
// outcome within the wait.
func unconfirmedLine(r service.InstanceReload) string {
	return fmt.Sprintf("reload sent to the running instance (%s), not confirmed within %s (it may still be reloading; see its log)",
		instanceLabel(r), applyWait)
}

// applyProfileEdit asks every running instance that reads path to
// reload it and reports what each recorded. unchanged is the clause
// added when the reload changed no profile on the instance (rm of a
// name it did not serve). A refused reload, or an instance that does
// not reload, is an error: the file stays written.
func applyProfileEdit(ctx context.Context, path, unchanged string) (profileApply, error) {
	req, err := reloadRequest(path, 0)
	if err != nil {
		return profileApply{}, err
	}
	rep, err := service.ReloadInstances(ctx, req)
	if err != nil {
		return profileApply{}, fmt.Errorf("written, not applied: %w", err)
	}
	if rep.NoSignal {
		return profileApply{state: appliesNextStart, line: "this platform cannot reload a running instance; applies at next start"}, nil
	}
	if len(rep.Instances) == 0 {
		return profileApply{state: appliesNextStart, line: "no running dpkms instance reads " + path + "; applies at next start"}, nil
	}
	var applied, unconfirmed []string
	changed := false
	for _, r := range rep.Instances {
		switch r.State {
		case service.ReloadRefused:
			return profileApply{}, fmt.Errorf("written, not applied: the running instance (%s) refused the reload: %s",
				instanceLabel(r), r.Refusal())
		case service.ReloadUnsupported:
			return profileApply{}, notReloadingError("written, not applied: ", r)
		case service.ReloadUnconfirmed:
			unconfirmed = append(unconfirmed, unconfirmedLine(r))
		default:
			label := instanceLabel(r)
			if r.ProfilesChanged() {
				changed = true
			} else {
				label += "; " + unchanged
			}
			applied = append(applied, label)
		}
	}
	if len(unconfirmed) > 0 {
		return profileApply{state: appliesUnconfirmed, line: "written; " + strings.Join(unconfirmed, "; ")}, nil
	}
	return profileApply{state: appliesNow, line: "applied to the running instance (" + strings.Join(applied, "), (") + ")",
		profilesChanged: changed}, nil
}

// reportProfileEdit applies the edit to the running instance and prints
// what changed and how it applies, in the form asked for. unchanged is
// as for applyProfileEdit.
func reportProfileEdit(cmd *cobra.Command, path, unchanged string, doc map[string]any, line string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := applyProfileEdit(ctx, path, unchanged)
	if err != nil {
		return err
	}
	if isJSONOutput() {
		doc["applies"] = res.state
		if res.state == appliesNow {
			doc["profiles_changed"] = res.profilesChanged
		}
		return outputJSON(cmd.OutOrStdout(), doc)
	}
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
		return err
	}
	w := cmd.OutOrStdout()
	if res.state == appliesUnconfirmed {
		w = cmd.ErrOrStderr()
	}
	_, err = fmt.Fprintln(w, res.line)
	return err
}

func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}
