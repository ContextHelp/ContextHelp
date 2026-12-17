package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// CreateImport handles batch import creation.
func CreateImport(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Content string `json:"content"`
			Data    string `json:"data"`
			Format  string `json:"format"` // "jsonl", "csv", "tsv", "markdown", "opml"
			DryRun  bool   `json:"dry_run"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body")
			return
		}
		// Accept either "content" or "data" field.
		if req.Content == "" {
			req.Content = req.Data
		}
		if req.Content == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "content or data is required")
			return
		}
		if req.Format == "" {
			req.Format = service.ImportFormatJSONL
		}

		if req.DryRun {
			WriteJSON(w, http.StatusOK, map[string]any{
				"dry_run": true,
				"status":  "dry_run",
			})
			return
		}

		batch, err := svc.CreateBatch(r.Context(), req.Content, req.Format)
		if err != nil {
			if writeAdmissionRefusal(w, err) {
				return
			}
			code := http.StatusInternalServerError
			if strings.Contains(err.Error(), "exceeds limit") {
				code = http.StatusRequestEntityTooLarge
			} else if strings.Contains(err.Error(), "invalid") {
				code = http.StatusBadRequest
			}
			WriteError(w, code, "INVALID_REQUEST", err.Error())
			return
		}

		if batch.Refusal == nil {
			WriteJSON(w, http.StatusAccepted, batch)
			return
		}
		// Admission stopped the batch: 202 with where to resume and
		// when.
		wait, _ := admission.RetryAfter(batch.Refusal)
		secs := admission.RetryAfterSeconds(wait)
		code := CodeRateLimited
		if errors.Is(batch.Refusal, admission.ErrOverloaded) {
			code = CodeOverloaded
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		WriteJSON(w, http.StatusAccepted, struct {
			*service.BatchResult
			NotAdmittedCode string `json:"not_admitted_code"`
			RetryAfterS     int    `json:"retry_after_s"`
		}{batch, code, secs})
	}
}

// GetImport returns a batch import by ID.
func GetImport(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		batch, err := svc.GetBatch(r.Context(), id)
		if err != nil {
			WriteError(w, http.StatusNotFound, CodeNotFound, "batch not found")
			return
		}
		WriteJSON(w, http.StatusOK, batch)
	}
}
