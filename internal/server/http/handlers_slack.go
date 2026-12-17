package http

import (
	"encoding/json"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// RunSlackImport handles POST /api/v1/importers/slack/run: one
// import.slack run over an unpacked export directory on the server
// (service.RunImporter).
//
// Request body:
//
//	{
//	  "profile":    "optional profile name",
//	  "export_dir": "/path/to/unpacked/slack/export",
//	  "channel":    ["general", "dev"],       // optional channel filter
//	  "since":      "2026-01-01T00:00:00Z",   // optional time filter (RFC3339)
//	  "max_items":  1000,                      // optional cap (0 = all)
//	  "dry_run":    false
//	}
func RunSlackImport(svc *service.Service) http.HandlerFunc {
	return runImporter(svc, service.ImporterSlack)
}

// runImporter decodes an importer run request and answers the run: 202
// with the run, 200 for a dry run.
func runImporter(svc *service.Service, kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.ImporterRunRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		run, err := svc.RunImporter(r.Context(), kind, req)
		if err != nil {
			importerErrors.write(w, r, err)
			return
		}
		status := http.StatusAccepted
		if run.DryRun {
			status = http.StatusOK
		}
		WriteJSON(w, status, run)
	}
}

// importerErrors is the importer runs' error table.
var importerErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidSubmission", is: []error{service.ErrInvalidSubmission}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrOwnerOnlyImporter", is: []error{service.ErrOwnerOnlyImporter}, status: http.StatusForbidden, code: "FORBIDDEN"},
}}
