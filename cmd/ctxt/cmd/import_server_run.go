package cmd

import (
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// importerRun is the answer of POST /api/v1/importers/<kind>/run.
type importerRun struct {
	RunID    string `json:"run_id"`
	DryRun   bool   `json:"dry_run"`
	Status   string `json:"status"`
	Pipeline string `json:"pipeline"`
}

// importerRunBody is the request body every server-run mode sends; each
// importer fills the fields it takes.
type importerRunBody struct {
	Profile    string     `json:"profile,omitempty"`
	ExportDir  string     `json:"export_dir,omitempty"`
	ExportFile string     `json:"export_file,omitempty"`
	Channel    []string   `json:"channel,omitempty"`
	Since      *time.Time `json:"since,omitempty"`
	MaxItems   int        `json:"max_items,omitempty"`
	DryRun     bool       `json:"dry_run,omitempty"`
}

// runImporterOnServer starts one importer run of kind on the server: the
// server reads the export and enqueues one job per item, so nothing is
// parsed here. It prints the run; a dry run starts nothing. When the
// server asks to wait (up to 60 s) the run is asked for again, twice at
// most.
func runImporterOnServer(cmd *cobra.Command, kind string, body importerRunBody) error {
	retry, err := retryOption(cmd)
	if err != nil {
		return err
	}
	dc, err := newDpkmsClient(cmd, 0, retry)
	if err != nil {
		return err
	}
	body.DryRun, _ = cmd.Flags().GetBool("dry-run")
	if profile, _ := cmd.Flags().GetString("profile"); profile != "" {
		body.Profile = profile
	}
	var run importerRun
	// A refusal to wait (429 or 503 with Retry-After) started nothing: it
	// is waited out and resent. Nothing else is resent: a run may have
	// started.
	req := dpkmsclient.Request{Method: http.MethodPost, Path: "/api/v1/importers/" + kind + "/run",
		Body: body, Resend: body, ResendOnlyWhenAsked: true}
	if err := dc.Do(cmd.Context(), req, &run); err != nil {
		return fmt.Errorf("import %s on the server: %w", kind, err)
	}
	out := cmd.OutOrStdout()
	if run.DryRun {
		fmt.Fprintf(out, "Dry run: the server would start a %s run (pipeline %s)\n", kind, run.Pipeline)
		return nil
	}
	fmt.Fprintf(out, "Import run: %s (%s, pipeline %s)\n", run.RunID, run.Status, run.Pipeline)
	return nil
}
