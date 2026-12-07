package http

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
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
			writeAnalyzeError(w, err)
			return
		}

		WriteJSON(w, http.StatusAccepted, res)
	}
}

func writeAnalyzeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidContentEncoding),
		errors.Is(err, service.ErrInvalidSubmission),
		errors.Is(err, storage.ErrInvalidCollection):
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, service.ErrPipelineNotFound):
		WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND", err.Error())
	case errors.Is(err, service.ErrPipelineArchived):
		WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, service.ErrAmbiguousCollection):
		WriteError(w, http.StatusConflict, "AMBIGUOUS_COLLECTION", err.Error())
	case errors.Is(err, storage.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, err.Error())
	default:
		slog.Error("analyze failed", "err", err)
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "analyze failed; see the server log")
	}
}
