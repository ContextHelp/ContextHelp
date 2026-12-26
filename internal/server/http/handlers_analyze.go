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

		res, err := svc.SubmitAnalyze(r.Context(), req)
		if err != nil {
			if writeFieldRefusal(w, err) {
				return
			}
			analyzeErrors.write(w, r, err)
			return
		}

		// job_id names an enqueued job, object_id an object the
		// submission settled on without one (raw store, dropped
		// duplicate): a caller polls only a job. An identical request
		// in the dedup window answers 200 with its job: nothing enqueued.
		// So does an automatic resend (no_replay) whose key names a
		// failed job: status "failed", replayed false, not re-run; and a
		// resubmit merged into the earlier capture: resubmit "updated".
		status := http.StatusAccepted
		if res.Deduplicated != "" || res.Status != "" || res.Resubmit != "" {
			status = http.StatusOK
		}
		WriteJSON(w, status, res)
	}
}

// analyzeErrors is POST /analyze's error table.
var analyzeErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidContentEncoding", is: []error{service.ErrInvalidContentEncoding}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	// An unsupported type is a 422 the caller can act on, not a job
	// the worker would drop.
	{name: "ErrPipelineNotFound", is: []error{service.ErrPipelineNotFound}, status: http.StatusUnprocessableEntity, code: "PIPELINE_NOT_FOUND"},
	{name: "ErrPipelineArchived", is: []error{service.ErrPipelineArchived}, status: http.StatusConflict, code: "CONFLICT"},
	// A raw re-submission whose body the stored object refuses (held,
	// encrypted, a captured original).
	{name: "ErrObjectHeld", is: []error{storage.ErrObjectHeld}, status: http.StatusConflict, code: "OBJECT_HELD"},
	// Nothing was stored: the source was erased and stays erased.
	sourceErasedRule,
	{name: "ErrCannotReanalyze", is: []error{upgrade.ErrCannotReanalyze}, status: http.StatusConflict, code: "CONFLICT"},
	// The object kept changing under the replacement: retry.
	{name: "ErrObjectChanged", is: []error{storage.ErrObjectChanged}, status: http.StatusConflict, code: "CONFLICT"},
	ownerOnlyFieldRule,
	// A note or data over its limit is the caller's to fix.
	{name: "ErrInvalidSubmission", is: []error{service.ErrInvalidSubmission}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
}}
