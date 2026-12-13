package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// analyzeRequestBody is the request body bounded by the instance's analyze
// limit (service.AnalyzeBodyLimit); unbounded when there is none.
func analyzeRequestBody(w http.ResponseWriter, r *http.Request, svc *service.Service) io.Reader {
	if limit := svc.AnalyzeBodyLimit(); limit > 0 {
		return http.MaxBytesReader(w, r.Body, limit)
	}
	return r.Body
}

// Analyze handles content analysis requests.
func Analyze(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.AnalyzeRequest
		if err := json.NewDecoder(analyzeRequestBody(w, r, svc)).Decode(&req); err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the analyze limit")
				return
			}
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}

		if req.Content == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "content is required")
			return
		}

		if req.Type == "" {
			req.Type = "text"
		}

		res, err := svc.AnalyzeSubmission(r.Context(), req)
		if err != nil {
			if errors.Is(err, service.ErrInvalidContentEncoding) {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
				return
			}
			// surface unsupported types as 422 so callers see a
			// clear, actionable error instead of a generic 500. Previously
			// this path silently enqueued a job referencing a non-existent
			// pipeline and the worker dropped the job.
			if errors.Is(err, service.ErrPipelineNotFound) {
				WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND", err.Error())
				return
			}
			if errors.Is(err, service.ErrPipelineArchived) {
				WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
				return
			}
			// a raw re-submission whose body the stored object refuses
			// (held, encrypted, a captured original).
			if errors.Is(err, storage.ErrObjectHeld) {
				WriteError(w, http.StatusConflict, "OBJECT_HELD", err.Error())
				return
			}
			if errors.Is(err, upgrade.ErrCannotReanalyze) {
				WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
				return
			}
			// the object kept changing under the replacement: retry.
			if errors.Is(err, storage.ErrObjectChanged) {
				WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
				return
			}
			if writeOwnerOnlyField(w, err) {
				return
			}
			// a note or data over its limit is the caller's to fix.
			if errors.Is(err, service.ErrInvalidSubmission) {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		// job_id names an enqueued job, object_id an object the
		// submission settled on without one (raw store, dropped
		// duplicate): a caller polls only a job.
		WriteJSON(w, http.StatusAccepted, res)
	}
}
