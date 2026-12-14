package cmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// errNoReloadSignal: the platform has no signal to ask a running
// instance to reload its config.
var errNoReloadSignal = errors.New("no reload signal on this platform")

// Seams for applying a profile edit to the running instance; tests
// swap them for a stub instance.
var (
	// reloadInstance asks the process pid to reload its config.
	reloadInstance = sendReloadSignal
	// instanceProfiles reads the profiles the instance info serves.
	instanceProfiles = fetchInstanceProfiles
	// applyWait bounds the wait for the instance to serve the edit.
	applyWait = 2 * time.Second
)

// How an edit reached the running instance, as reported under
// "applies" in --format json.
const (
	appliesNow         = "applied"
	appliesNextStart   = "next_start"
	appliesUnconfirmed = "unconfirmed"
)

// profileApply is the outcome of applying an edit: state is one of the
// applies* values, line the sentence the operator reads.
type profileApply struct {
	state string
	line  string
}

// applyProfileEdit asks every running instance that reads path to
// reload it, then waits until each serves the edit (served reports
// whether a profile list carries it). An instance still serving the old
// profiles after applyWait refused the reload: that is an error, the
// file stays written.
func applyProfileEdit(ctx context.Context, path string, served func([]dpkmsclient.Profile) bool) (profileApply, error) {
	targets, err := instancesReading(path)
	if err != nil {
		return profileApply{}, err
	}
	if len(targets) == 0 {
		return profileApply{appliesNextStart, "no running dpkms instance reads " + path + "; applies at next start"}, nil
	}
	var applied, unconfirmed []string
	for _, info := range targets {
		if err := reloadInstance(info.PID); err != nil {
			if errors.Is(err, errNoReloadSignal) {
				return profileApply{appliesNextStart, "this platform cannot reload a running instance; applies at next start"}, nil
			}
			return profileApply{}, fmt.Errorf("written, not applied: reload pid %d: %w", info.PID, err)
		}
		ok, readErr := waitServed(ctx, info, served)
		switch {
		case ok:
			applied = append(applied, fmt.Sprintf("pid %d, port %d", info.PID, info.Port))
		case readErr != nil:
			unconfirmed = append(unconfirmed, readErr.Error())
		default:
			return profileApply{}, fmt.Errorf("written, not applied: the running instance (pid %d, port %d) refused the reload "+
				"(restart needed or invalid profiles; see its log)", info.PID, info.Port)
		}
	}
	if len(unconfirmed) > 0 {
		return profileApply{appliesUnconfirmed, "written; reload sent, not confirmed: " + strings.Join(unconfirmed, "; ")}, nil
	}
	return profileApply{appliesNow, "applied to the running instance (" + strings.Join(applied, "; ") + ")"}, nil
}

// waitServed polls info's profiles until served accepts them or
// applyWait passes. readErr is the last read failure when no read
// succeeded since.
func waitServed(ctx context.Context, info pidfile.Info, served func([]dpkmsclient.Profile) bool) (ok bool, readErr error) {
	deadline := time.Now().Add(applyWait)
	for {
		ps, err := instanceProfiles(ctx, info)
		if err == nil && served(ps) {
			return true, nil
		}
		readErr = err
		if time.Now().After(deadline) {
			return false, readErr
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// instancesReading lists the running instances whose config file is
// path. An instance started without -c reads the default config file.
func instancesReading(path string) ([]pidfile.Info, error) {
	runDir, err := config.RunDirPath(dataDir())
	if err != nil {
		return nil, fmt.Errorf("run dir: %w", err)
	}
	all, err := pidfile.Scan(runDir)
	if err != nil {
		return nil, fmt.Errorf("scan instances: %w", err)
	}
	want := absPath(path)
	var out []pidfile.Info
	for _, info := range all {
		read := info.ConfigPath
		if read == "" {
			read = config.GetConfigPath(binName)
		}
		if absPath(read) == want {
			out = append(out, info)
		}
	}
	return out, nil
}

func absPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

// fetchInstanceProfiles reads GET /profiles from the instance on
// loopback at info.Port, with the configured token.
func fetchInstanceProfiles(ctx context.Context, info pidfile.Info) ([]dpkmsclient.Profile, error) {
	tok := ""
	if cfg != nil {
		tok = cfg.Server.Token
	}
	c, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: fmt.Sprintf("http://127.0.0.1:%d", info.Port), Token: tok},
		dpkmsclient.WithTimeout(time.Second))
	if err != nil {
		return nil, err
	}
	return c.Profiles(ctx)
}

// profileHas reports whether a profile list holds name.
func profileHas(name string) func([]dpkmsclient.Profile) bool {
	return func(ps []dpkmsclient.Profile) bool {
		for _, p := range ps {
			if p.Slug == name {
				return true
			}
		}
		return false
	}
}

// profileLacks reports whether a profile list lacks name.
func profileLacks(name string) func([]dpkmsclient.Profile) bool {
	has := profileHas(name)
	return func(ps []dpkmsclient.Profile) bool { return !has(ps) }
}

// schemaAt reports whether name's schema is at version or later.
func schemaAt(name string, version int) func([]dpkmsclient.Profile) bool {
	return func(ps []dpkmsclient.Profile) bool {
		for _, p := range ps {
			if p.Slug == name {
				return p.Schema.Version >= version
			}
		}
		return false
	}
}

// reportProfileEdit applies the edit to the running instance and prints
// what changed and how it applies, in the form asked for.
func reportProfileEdit(cmd *cobra.Command, path string, served func([]dpkmsclient.Profile) bool, doc map[string]any, line string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := applyProfileEdit(ctx, path, served)
	if err != nil {
		return err
	}
	if isJSONOutput() {
		doc["applies"] = res.state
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
