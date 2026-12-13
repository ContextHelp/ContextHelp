package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// captureSubmission carries the optional submission fields every capture
// body shares; each maps onto the AnalyzeRequest field of the same name.
type captureSubmission struct {
	Hints          []string `json:"hints,omitempty"`
	Note           string   `json:"note,omitempty"`
	Profile        string   `json:"profile,omitempty"`
	SourceKey      string   `json:"source_key,omitempty"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
}

// apply copies the shared submission fields onto req.
func (c captureSubmission) apply(req service.AnalyzeRequest) service.AnalyzeRequest {
	req.Hints = c.Hints
	req.Note = c.Note
	req.Profile = c.Profile
	req.SourceKey = c.SourceKey
	req.IdempotencyKey = c.IdempotencyKey
	return req
}

// capturePageRequest is the body for POST /api/v1/capture/page.
type capturePageRequest struct {
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	Content      string     `json:"content"`
	Pipeline     string     `json:"pipeline,omitempty"`
	AuthState    string     `json:"auth_state,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ExpiryScope  string     `json:"expiry_scope,omitempty"`
	Encrypt      bool       `json:"encrypt,omitempty"`
	EncryptScope string     `json:"encrypt_scope,omitempty"`
	captureSubmission
}

// captureSelectionRequest is the body for POST /api/v1/capture/selection.
type captureSelectionRequest struct {
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	Selection    string     `json:"selection"`
	Pipeline     string     `json:"pipeline,omitempty"`
	AuthState    string     `json:"auth_state,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ExpiryScope  string     `json:"expiry_scope,omitempty"`
	Encrypt      bool       `json:"encrypt,omitempty"`
	EncryptScope string     `json:"encrypt_scope,omitempty"`
	captureSubmission
}

// captureElementRequest is the body for POST /api/v1/capture/element.
type captureElementRequest struct {
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	Selector     string     `json:"selector"`
	Content      string     `json:"content"`
	Pipeline     string     `json:"pipeline,omitempty"`
	AuthState    string     `json:"auth_state,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ExpiryScope  string     `json:"expiry_scope,omitempty"`
	Encrypt      bool       `json:"encrypt,omitempty"`
	EncryptScope string     `json:"encrypt_scope,omitempty"`
	captureSubmission
}

// CapturePage handles POST /api/v1/capture/page.
// With content, the client-extracted page text is ingested as is under
// the URL as source, routed by its shape (never refetched); without, the
// server fetches the URL on the url.* pipeline routing picks for it.
func CapturePage(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req capturePageRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
			return
		}
		if req.URL == "" {
			WriteError(w, http.StatusBadRequest, "MISSING_URL", "url is required")
			return
		}

		ar := service.AnalyzeRequest{
			Content:      req.Content,
			Type:         "text",
			Pipeline:     req.Pipeline,
			Source:       req.URL,
			SourceTitle:  req.Title,
			AuthState:    req.AuthState,
			ExpiresAt:    req.ExpiresAt,
			ExpiryScope:  req.ExpiryScope,
			Encrypt:      req.Encrypt,
			EncryptScope: req.EncryptScope,
		}
		if req.Content == "" {
			ar.Content = req.URL
			ar.Type = "url"
		}
		enqueueCapture(w, r, svc, req.apply(ar))
	}
}

// CaptureSelection handles POST /api/v1/capture/selection.
// Captures selected text from a web page.
func CaptureSelection(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req captureSelectionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
			return
		}
		if req.Selection == "" {
			WriteError(w, http.StatusBadRequest, "MISSING_SELECTION", "selection is required")
			return
		}

		enqueueCapture(w, r, svc, req.apply(service.AnalyzeRequest{
			Content:      req.Selection,
			Type:         "text",
			Pipeline:     req.Pipeline,
			Source:       req.URL,
			SourceTitle:  req.Title,
			AuthState:    req.AuthState,
			ExpiresAt:    req.ExpiresAt,
			ExpiryScope:  req.ExpiryScope,
			Encrypt:      req.Encrypt,
			EncryptScope: req.EncryptScope,
		}))
	}
}

// CaptureElement handles POST /api/v1/capture/element.
// Captures the text content of a specific DOM element.
func CaptureElement(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req captureElementRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
			return
		}
		if req.Content == "" {
			WriteError(w, http.StatusBadRequest, "MISSING_CONTENT", "content is required")
			return
		}

		enqueueCapture(w, r, svc, req.apply(service.AnalyzeRequest{
			Content:      req.Content,
			Type:         "text",
			Pipeline:     req.Pipeline,
			Source:       req.URL,
			SourceTitle:  req.Title,
			AuthState:    req.AuthState,
			ExpiresAt:    req.ExpiresAt,
			ExpiryScope:  req.ExpiryScope,
			Encrypt:      req.Encrypt,
			EncryptScope: req.EncryptScope,
		}))
	}
}

// enqueueCapture runs a browser capture through Analyze and answers 202
// with the job ID; an empty req.Pipeline is routed by the service as on
// /analyze.
func enqueueCapture(w http.ResponseWriter, r *http.Request, svc *service.Service, req service.AnalyzeRequest) {
	jobID, err := svc.Analyze(r.Context(), req)
	if err != nil {
		if errors.Is(err, service.ErrPipelineNotFound) {
			WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND", err.Error())
			return
		}
		if errors.Is(err, service.ErrPipelineArchived) {
			WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
			return
		}
		// a hint the tag rule refuses or a note over its limit.
		if errors.Is(err, service.ErrInvalidSubmission) {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}
		WriteError(w, http.StatusInternalServerError, "ANALYZE_FAILED", err.Error())
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]string{"job_id": jobID})
}

// ListRecentCaptures handles GET /api/v1/capture/recent.
// Returns the last 10 URL-sourced jobs (source starting with "http"):
// page captures with or without content, selections and elements.
func ListRecentCaptures(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		jobs, _, err := svc.ListJobs(r.Context(), storage.JobFilter{
			SourcePrefix: "http",
			Limit:        10,
		})
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "LIST_FAILED", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"items": jobs, "total": len(jobs)})
	}
}
