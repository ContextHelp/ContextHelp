package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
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
	Profile     string     `json:"profile,omitempty"`
	ExportDir   string     `json:"export_dir,omitempty"`
	ExportFile  string     `json:"export_file,omitempty"`
	Channel     []string   `json:"channel,omitempty"`
	AccessToken string     `json:"access_token,omitempty"`
	Path        string     `json:"path,omitempty"`
	Cursor      string     `json:"cursor,omitempty"`
	Recursive   bool       `json:"recursive,omitempty"`
	Since       *time.Time `json:"since,omitempty"`
	MaxItems    int        `json:"max_items,omitempty"`
	DryRun      bool       `json:"dry_run,omitempty"`
}

// runImporterOnServer starts one importer run of kind on the server: the
// server reads the export and enqueues one job per item, so nothing is
// parsed here. It prints the run; a dry run starts nothing.
func runImporterOnServer(cmd *cobra.Command, kind string, body importerRunBody) error {
	dc, err := newDpkmsClient(cmd, 0)
	if err != nil {
		return err
	}
	body.DryRun, _ = cmd.Flags().GetBool("dry-run")
	if profile, _ := cmd.Flags().GetString("profile"); profile != "" {
		body.Profile = profile
	}
	var run importerRun
	if err := dc.Post(cmd.Context(), "/api/v1/importers/"+kind+"/run", body, &run); err != nil {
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
