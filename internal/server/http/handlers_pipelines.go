package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"hop.top/kit/go/runtime/domain"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// CreatePipeline handles pipeline creation.
func CreatePipeline(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.CreatePipelineRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}

		if req.Name == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "name is required")
			return
		}

		if req.Steps == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "steps is required")
			return
		}

		id, err := svc.CreatePipeline(withPolicyContext(r), req)
		if err != nil {
			if writePolicyError(w, r, err) {
				return
			}
			switch {
			case errors.Is(err, service.ErrInstalledStepScope):
				session := false
				if p, ok := authn.FromContext(r.Context()); ok {
					session = p.IsSession()
				}
				writeInsufficientScope(w, authn.ScopeAdminSteps, session)
			case errors.Is(err, service.ErrProtectedPipeline):
				WriteError(w, http.StatusForbidden, "PROTECTED_PIPELINE", err.Error())
			case errors.Is(err, domain.ErrValidation):
				WriteError(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error())
			case errors.Is(err, domain.ErrConflict):
				WriteError(w, http.StatusConflict, "DUPLICATE_NAME", fmt.Sprintf("pipeline %q already exists", req.Name))
			case errors.Is(err, service.ErrStepValidationUnavailable):
				// A misconfigured server, not a bad request: 500 with a code that says so.
				WriteError(w, http.StatusInternalServerError, "STEP_VALIDATION_UNAVAILABLE", err.Error())
			case strings.Contains(err.Error(), "parse steps") || strings.Contains(err.Error(), "invalid JSON"):
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			default:
				WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			}
			return
		}

		WriteJSON(w, http.StatusCreated, map[string]string{
			"id": id,
		})
	}
}

// ListPipelines handles pipeline listing.
func ListPipelines(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filter := storage.PipelineFilter{
			Name:            r.URL.Query().Get("name"),
			IncludeArchived: flagParam(r.URL.Query(), "include_archived"),
			OnlyArchived:    flagParam(r.URL.Query(), "only_archived"),
		}

		pipelines, total, err := svc.ListPipelines(r.Context(), filter)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		WriteJSON(w, http.StatusOK, map[string]any{
			"pipelines": pipelines,
			"total":     total,
		})
	}
}

// GetPipeline handles pipeline retrieval.
func GetPipeline(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "name is required")
			return
		}

		pipeline, err := svc.GetPipeline(r.Context(), name)
		if err != nil {
			WriteError(w, http.StatusNotFound, CodeNotFound, "pipeline not found")
			return
		}

		WriteJSON(w, http.StatusOK, pipeline)
	}
}

// DeletePipeline handles pipeline deletion.
func DeletePipeline(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "name is required")
			return
		}

		if err := svc.DeletePipeline(withPolicyContext(r), name); err != nil {
			if writePolicyError(w, r, err) {
				return
			}
			statusCode := http.StatusInternalServerError
			errCode := "INTERNAL_ERROR"
			if strings.Contains(err.Error(), "PROTECTED") || strings.Contains(err.Error(), "built-in") {
				statusCode = http.StatusForbidden
				errCode = "PROTECTED_PIPELINE"
			} else if strings.Contains(err.Error(), "no rows") || strings.Contains(err.Error(), "not found") {
				statusCode = http.StatusNotFound
				errCode = CodeNotFound
			}
			WriteError(w, statusCode, errCode, err.Error())
			return
		}

		WriteJSON(w, http.StatusNoContent, nil)
	}
}

// ArchivePipeline handles pipeline archiving.
func ArchivePipeline(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "name is required")
			return
		}

		if err := svc.ArchivePipeline(withPolicyContext(r), name); err != nil {
			if writePolicyError(w, r, err) {
				return
			}
			// The service does a Get-before-Update inside the service so
			// the kit pre-events fire on a real entity. That moved the
			// not-found surface from a silent no-op (storage UPDATE
			// affecting 0 rows) into an explicit "pipeline %q not
			// found" error. Mirror DeletePipeline's mapping so the
			// HTTP contract stays at 404 instead of regressing to 500.
			if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "no rows") {
				WriteError(w, http.StatusNotFound, CodeNotFound, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		WriteJSON(w, http.StatusOK, map[string]string{
			"status": "archived",
		})
	}
}

// UnarchivePipeline handles pipeline unarchiving.
func UnarchivePipeline(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if name == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "name is required")
			return
		}

		if err := svc.UnarchivePipeline(withPolicyContext(r), name); err != nil {
			if writePolicyError(w, r, err) {
				return
			}
			// Same not-found surface as ArchivePipeline (service
			// Get-before-Update). Map to 404 so a request against a
			// missing pipeline keeps the prior HTTP contract.
			if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "no rows") {
				WriteError(w, http.StatusNotFound, CodeNotFound, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}

		WriteJSON(w, http.StatusOK, map[string]string{
			"status": "unarchived",
		})
	}
}

// Enqueue handles unified enqueue endpoint.
func Enqueue(svc *service.Service) http.HandlerFunc {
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

		res, err := svc.EnqueueSubmission(r.Context(), req)
		if err != nil {
			enqueueErrors.write(w, r, err)
			return
		}
		if res.Deduplicated != "" {
			WriteJSON(w, http.StatusOK, map[string]any{
				"job_id": res.JobID, "deduplicated": res.Deduplicated, "duplicate_age_s": res.DuplicateAgeS,
			})
			return
		}
		if res.Status != "" {
			WriteJSON(w, http.StatusOK, map[string]any{"job_id": res.JobID, "status": res.Status, "replayed": false})
			return
		}
		WriteJSON(w, http.StatusAccepted, map[string]string{
			"job_id": res.JobID,
		})
	}
}

// enqueueErrors is POST /pipelines/enqueue's error table. An unknown
// pipeline is a 400 here (a 422 on /analyze), from either layer that
// reports it: the service's pre-flight registry check or the queue's
// validator deeper in Enqueue.
var enqueueErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	ownerOnlyFieldRule,
	{name: "ErrInvalidContentEncoding", is: []error{service.ErrInvalidContentEncoding}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrPipelineNotFound", is: []error{service.ErrPipelineNotFound, jobs.ErrPipelineNotFound, service.ErrInvalidSubmission},
		status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrPipelineArchived", is: []error{service.ErrPipelineArchived}, status: http.StatusConflict, code: "CONFLICT"},
	sourceErasedRule,
}}
