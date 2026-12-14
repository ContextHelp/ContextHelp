//go:build windows

package cmd

import (
	"context"
	"fmt"
	"os"
	"syscall"

	"github.com/spf13/cobra"
	kitconfig "hop.top/kit/go/core/config"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// stopSignals end serve. Windows has no restart or reload signal.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

func isRestartSignal(os.Signal) bool { return false }

// holdReloadSignal is a no-op: Windows has no SIGHUP.
func holdReloadSignal() {}

// watchConfigReload watches nothing and says so: Windows has no SIGHUP,
// so config changes apply at the next start.
func watchConfigReload(context.Context, *kitconfig.Reloadable[config.Config]) bool { return false }

// rebootInstance refuses: restart relies on unix signals.
func rebootInstance(*cobra.Command) error {
	return fmt.Errorf("dpkms reboot needs unix signals; restart the service instead")
}

// sendReloadSignal refuses: Windows has no reload signal.
func sendReloadSignal(int) error { return service.ErrNoReloadSignal }
