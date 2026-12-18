package http

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// RunDropboxImport handles POST /api/v1/importers/dropbox/run: one
// dropbox.sync run over a Dropbox folder (service.RunImporter).
func RunDropboxImport(svc *service.Service) http.HandlerFunc {
	return runImporter(svc, service.ImporterDropbox)
}

// GetImporterRun handles GET /api/v1/importers/runs/{id}.
// Returns the job status for an importer run.
func GetImporterRun(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		job, err := svc.Store(r.Context()).Jobs().Get(r.Context(), id)
		if err != nil {
			WriteError(w, http.StatusNotFound, CodeNotFound, "run not found")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"run_id":     job.ID,
			"status":     string(job.Status),
			"pipeline":   job.Pipeline,
			"source":     job.Source,
			"error":      job.Error,
			"created_at": job.CreatedAt,
			"updated_at": job.UpdatedAt,
		})
	}
}
