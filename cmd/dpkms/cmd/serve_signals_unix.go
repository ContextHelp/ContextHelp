//go:build !windows

package cmd

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
	kitconfig "hop.top/kit/go/core/config"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// stopSignals end serve: SIGINT and SIGTERM shut it down, SIGUSR2
// (dpkms reboot) restarts it. SIGHUP is not among them: it reloads
// the config (watchConfigReload), so a serve whose terminal closes
// keeps running.
var stopSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR2}

// isRestartSignal reports whether sig asks serve to restart.
func isRestartSignal(sig os.Signal) bool { return sig == syscall.SIGUSR2 }

// watchConfigReload reloads r on every SIGHUP until ctx ends. SIGHUP
// is ignored first, so one arriving before the watch registers is
// dropped instead of ending the process.
func watchConfigReload(ctx context.Context, r *kitconfig.Reloadable[config.Config]) {
	signal.Ignore(syscall.SIGHUP)
	go func() { _ = r.WatchSignal(ctx, syscall.SIGHUP) }()
}

// rebootInstance sends the restart signal to the running instance.
func rebootInstance(cmd *cobra.Command) error {
	return signalInstance(cmd, syscall.SIGUSR2, "SIGUSR2")
}

// sendReloadSignal asks the dpkms process pid to reload its config
// (SIGHUP).
func sendReloadSignal(pid int) error {
	return syscall.Kill(pid, syscall.SIGHUP)
}
