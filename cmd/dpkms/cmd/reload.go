package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/cli/cliconv"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

var reloadCmd = &cobra.Command{
	Use:   "reload",
	Short: "Reload a running dpkms instance's config after an edit",
	Long: `Ask the running dpkms instances that read the config file (-c, else
the user config file) to reload it, as SIGHUP does, and report what
each one recorded. Use it after editing the file by hand; dpkms profile
create, rm and schema reload on their own.

Only the profile section reloads. A change anywhere else is refused: the
instance keeps its current config and the change needs a restart
(dpkms reboot). A profile section that does not validate, or a file
that does not load, is refused the same way.

Outcomes:
  reloaded         the instance applied the file (names what changed); exit 0
  refused          the instance kept its config; the reason is printed; exit 1
  not confirmed    no outcome recorded within the wait; it may still be
                   reloading (see its log); exit 0, reported on stderr
  none running     no running instance reads the file; exit 0
An instance started by an older dpkms, which does not reload its config,
is not signaled: stop it (dpkms shutdown) and start it again; exit 1.

--port reloads the instance listening on that port instead, whatever
file it reads. Windows has no reload signal: changes apply at next
start. A serve started with the pod runner does not watch SIGHUP.

Examples:
  dpkms reload
  dpkms -c ./instance.yaml reload
  dpkms reload --port 8081`,
	Args: cobra.NoArgs,
	RunE: runReload,
}

func init() {
	rootCmd.AddCommand(reloadCmd)
	reloadCmd.Flags().Int("port", 0, "port of the instance to reload (default: every instance reading the config file)")

	// Swaps the running instance's config for the file's; the file is
	// not touched, and a second run reloads the same file again.
	cliconv.WithSideEffect(reloadCmd, cliconv.SideEffectWrite)
	cliconv.WithIdempotency(reloadCmd, cliconv.IdempotencyYes)
}

// reloadDoc is reload's --format json document.
type reloadDoc struct {
	Config    string                   `json:"config"`
	Reload    string                   `json:"reload"`
	Instances []service.InstanceReload `json:"instances"`
}

// Overall reload states in the json document; a refusal is an error.
const (
	reloadNoneRunning = "none_running"
	reloadNextStart   = "next_start"
)

func runReload(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	port, _ := cmd.Flags().GetInt("port")
	path := cfgFile
	if path == "" {
		path = config.GetConfigPath(binName)
	}
	path = absPath(path)
	req, err := reloadRequest(path, port)
	if err != nil {
		return err
	}
	rep, err := service.ReloadInstances(ctx, req)
	if err != nil {
		return err
	}

	doc := reloadDoc{Config: path, Instances: rep.Instances}
	var lines, warnings []string
	switch {
	case rep.NoSignal:
		doc.Reload = reloadNextStart
		lines = append(lines, "this platform cannot reload a running instance; changes apply at next start")
	case len(rep.Instances) == 0 && port != 0:
		return fmt.Errorf("no running dpkms instance found on port %d", port)
	case len(rep.Instances) == 0:
		doc.Reload = reloadNoneRunning
		lines = append(lines, "no running dpkms instance reads "+path+"; nothing to reload")
	default:
		doc.Reload = service.ReloadApplied
		for _, r := range rep.Instances {
			switch r.State {
			case service.ReloadRefused:
				return fmt.Errorf("the running instance (%s) refused the reload: %s; it keeps its current config",
					instanceLabel(r), r.Refusal())
			case service.ReloadUnsupported:
				return notReloadingError("", r)
			case service.ReloadUnconfirmed:
				doc.Reload = service.ReloadUnconfirmed
				warnings = append(warnings, unconfirmedLine(r))
			default:
				changed := "no changes"
				if len(r.Sections) > 0 {
					changed = "changed " + strings.Join(r.Sections, ", ")
				}
				lines = append(lines, fmt.Sprintf("reloaded the running instance (%s): %s", instanceLabel(r), changed))
			}
		}
	}

	if isJSONOutput() {
		if doc.Instances == nil {
			doc.Instances = []service.InstanceReload{}
		}
		return outputJSON(cmd.OutOrStdout(), doc)
	}
	for _, l := range lines {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), l); err != nil {
			return err
		}
	}
	for _, l := range warnings {
		if _, err := fmt.Fprintln(cmd.ErrOrStderr(), l); err != nil {
			return err
		}
	}
	return nil
}
