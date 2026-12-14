//go:build !windows

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	kitconfig "hop.top/kit/go/core/config"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// stopSignals end serve: SIGINT and SIGTERM shut it down, SIGUSR2
// (dpkms reboot) restarts it. SIGHUP is not among them: it reloads
// the config (watchConfigReload), so a serve whose terminal closes
// keeps running.
var stopSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR2}

// isRestartSignal reports whether sig asks serve to restart.
func isRestartSignal(sig os.Signal) bool { return sig == syscall.SIGUSR2 }

// holdReloadSignal ignores SIGHUP until watchConfigReload takes it
// over, so one arriving while serve starts is dropped instead of ending
// the process with no drain. Serve calls it first.
func holdReloadSignal() { signal.Ignore(syscall.SIGHUP) }

// watchConfigReload reloads r on every SIGHUP until ctx ends, and
// reports that it watches. SIGHUP stays ignored (holdReloadSignal)
// until the watch registers.
func watchConfigReload(ctx context.Context, r *kitconfig.Reloadable[config.Config]) bool {
	holdReloadSignal()
	go func() { _ = r.WatchSignal(ctx, syscall.SIGHUP) }()
	return true
}

// rebootInstance sends the restart signal to the running instance,
// refusing one started by an older build (takesRestartSignal).
func rebootInstance(cmd *cobra.Command) error {
	return signalInstance(cmd, syscall.SIGUSR2, "SIGUSR2", takesRestartSignal)
}

// takesRestartSignal refuses an instance that records no reload state:
// it was started by a build from before config reload, where SIGUSR2
// ends the process at once, with no drain.
func takesRestartSignal(runDir string, info pidfile.Info) error {
	s, err := pidfile.ReadReload(runDir, info.Port)
	if err == nil && s.PID == info.PID {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("reboot pid %d: read its reload state: %w", info.PID, err)
	}
	return fmt.Errorf("the instance on port %d (pid %d) was started by an older dpkms, where the restart signal "+
		"ends it with no drain; stop it (dpkms shutdown) and start it again", info.Port, info.PID)
}

// sendReloadSignal asks the dpkms process pid to reload its config
// (SIGHUP).
func sendReloadSignal(pid int) error {
	return syscall.Kill(pid, syscall.SIGHUP)
}
