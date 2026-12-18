package http

import (
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// RunDiscordImport handles POST /api/v1/importers/discord/run: one
// import.discord run over an export file on the server
// (service.RunImporter).
//
// Request body:
//
//	{
//	  "profile":     "optional profile name",
//	  "export_file": "/path/to/discord/export.json",
//	  "since":       "2026-01-01T00:00:00Z",   // optional time filter (RFC3339)
//	  "max_items":   1000,                       // optional cap (0 = all)
//	  "dry_run":     false
//	}
func RunDiscordImport(svc *service.Service) http.HandlerFunc {
	return runImporter(svc, service.ImporterDiscord)
}
