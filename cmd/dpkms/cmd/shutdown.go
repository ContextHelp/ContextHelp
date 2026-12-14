package cmd

import (
	"fmt"
	"os"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

var shutdownCmd = &cobra.Command{
	Use:     "shutdown",
	Aliases: []string{"stop"},
	Short:   "Stop a running dpkms instance (graceful)",
	Long: `Send SIGTERM to a running dpkms instance to trigger a graceful shutdown.

The target instance drains in-flight jobs, closes all servers, and exits.

By default targets the instance listening on server.port (config file,
overridden by CH_SERVER_PORT). Use --port to target a specific instance
when multiple are running.

Examples:
  dpkms shutdown
  dpkms stop
  dpkms shutdown --port 8081`,
	RunE: runShutdown,
}

func init() {
	rootCmd.AddCommand(shutdownCmd)
	shutdownCmd.Flags().Int("port", 0, "port of the instance to shut down (default: server.port / CH_SERVER_PORT)")

	// SIGTERM to a live daemon. The instance drains and exits; in-flight
	// work is interrupted and the process does not come back on its own.
	// Destructive.
	cliconv.WithSideEffect(shutdownCmd, cliconv.SideEffectDestructive)
	shutdownCmd.Flags().String("runner", "", "daemon runner: local (default) or pod (overrides daemon.runner)")
	shutdownCmd.Flags().String("pod", "", "existing pod name for --runner pod (overrides daemon.pod.name)")
	shutdownCmd.Flags().Bool("stop-pod", false, "with --runner pod, also stop the pod after dpkms exits")
}

func runShutdown(cmd *cobra.Command, _ []string) error {
	if handled, err := maybeRunShutdownPod(cmd, defaultDpkmsPodDeps); handled || err != nil {
		return err
	}
	return signalInstance(cmd, syscall.SIGTERM, "SIGTERM", nil)
}

// signalInstance sends sig (named sigName in the confirmation) to the
// running dpkms instance on --port, or on server.port when the flag is
// unset. A non-nil check runs on the instance first; its error refuses
// the signal.
func signalInstance(cmd *cobra.Command, sig syscall.Signal, sigName string, check func(runDir string, info pidfile.Info) error) error {
	port, _ := cmd.Flags().GetInt("port")
	if port == 0 {
		port = cfg.Server.Port
	}

	runDir, err := config.RunDirPath(dataDir())
	if err != nil {
		return fmt.Errorf("run dir: %w", err)
	}

	instances, err := pidfile.Scan(runDir)
	if err != nil {
		return fmt.Errorf("scan: %w", err)
	}

	for _, info := range instances {
		if info.Port == port {
			if check != nil {
				if err := check(runDir, info); err != nil {
					return err
				}
			}
			proc, err := os.FindProcess(info.PID)
			if err != nil {
				return fmt.Errorf("find process %d: %w", info.PID, err)
			}
			if err := proc.Signal(sig); err != nil {
				return fmt.Errorf("signal pid %d: %w", info.PID, err)
			}
			fmt.Printf("Sent %s to dpkms (pid %d, port %d)\n", sigName, info.PID, port)
			return nil
		}
	}

	return fmt.Errorf("no running dpkms instance found on port %d", port)
}
