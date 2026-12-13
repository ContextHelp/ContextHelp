package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// captureSubmission carries the optional submission fields every capture
// body shares; each maps onto the AnalyzeRequest field of the same name.
type captureSubmission struct {
	Hints []string `json:"hints,omitempty"`
	// Mentions are @namespace.slug or ctxt://entity/... strings, taken as
	// the inbox takes them (mentions.ParseSlice: an empty or unparseable
	// one is dropped, an entity not yet recorded becomes a thin one).
	Mentions       []string `json:"mentions,omitempty"`
	Note           string   `json:"note,omitempty"`
	Profile        string   `json:"profile,omitempty"`
	SourceKey      string   `json:"source_key,omitempty"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	AttachTo       string   `json:"attach_to,omitempty"`
	SittingID      string   `json:"sitting_id,omitempty"`
	// SuggestionsFeedback is the accept/dismiss decisions on suggested
	// tags and mentions made while drafting this capture; recorded only
	// once the capture is accepted.
	SuggestionsFeedback []service.SuggestionFeedback `json:"suggestions_feedback,omitempty"`
	Stance              string                       `json:"stance,omitempty"`
}

// apply copies the shared submission fields onto req.
func (c captureSubmission) apply(req service.AnalyzeRequest) service.AnalyzeRequest {
	req.Hints = c.Hints
	req.Mentions = c.Mentions
	req.Note = c.Note
	req.Profile = c.Profile
	req.SourceKey = c.SourceKey
	req.IdempotencyKey = c.IdempotencyKey
	req.AttachTo = c.AttachTo
	req.SittingID = c.SittingID
	req.Stance = c.Stance
	return req
}

// partOfPage links a selection or element captured from url to the page
// object of url, unless the body attaches it elsewhere.
func (c captureSubmission) partOfPage(req service.AnalyzeRequest, url string) service.AnalyzeRequest {
	if c.AttachTo == "" {
		req.PageSource = url
	}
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

// captureFragment carries the fields a selection and an element body
// share: the page they were taken from and how the capture is kept.
type captureFragment struct {
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	Pipeline     string     `json:"pipeline,omitempty"`
	AuthState    string     `json:"auth_state,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
	ExpiryScope  string     `json:"expiry_scope,omitempty"`
	Encrypt      bool       `json:"encrypt,omitempty"`
	EncryptScope string     `json:"encrypt_scope,omitempty"`
	captureSubmission
}

// enqueue captures content, supplied text under the URL as source,
// linked part-of the page object of the URL unless attached elsewhere;
// anchor is a selection's text-quote anchor (zero for an element).
func (f captureFragment) enqueue(w http.ResponseWriter, r *http.Request, svc *service.Service, content string, anchor storage.QuoteAnchor) {
	enqueueCapture(w, r, svc, f.partOfPage(f.apply(service.AnalyzeRequest{
		Anchor:          anchor,
		Content:         content,
		Type:            "text",
		SuppliedContent: true,
		Pipeline:        f.Pipeline,
		Source:          f.URL,
		SourceTitle:     f.Title,
		AuthState:       f.AuthState,
		ExpiresAt:       f.ExpiresAt,
		ExpiryScope:     f.ExpiryScope,
		Encrypt:         f.Encrypt,
		EncryptScope:    f.EncryptScope,
	}), f.URL), f.SuggestionsFeedback)
}

// captureSelectionRequest is the body for POST /api/v1/capture/selection.
// Anchor is the selection's text-quote anchor, kept for repainting the
// highlight on revisit (GET /api/v1/captures).
type captureSelectionRequest struct {
	Selection string               `json:"selection"`
	Anchor    *storage.QuoteAnchor `json:"anchor,omitempty"`
	captureFragment
}

// captureElementRequest is the body for POST /api/v1/capture/element.
type captureElementRequest struct {
	Selector string `json:"selector"`
	Content  string `json:"content"`
	captureFragment
}

// CapturePage handles POST /api/v1/capture/page.
// With content, the client-extracted page text is ingested as is, type
// text under the URL as source, whatever it looks like (never fetched);
// without, the server fetches the URL on the url.* pipeline routing picks
// for it. A source_key naming the page object of the URL (a stub
// included) updates it in place; without one the capture is its own
// object.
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
			Content:         req.Content,
			Type:            "text",
			SuppliedContent: true,
			Pipeline:        req.Pipeline,
			Source:          req.URL,
			SourceTitle:     req.Title,
			AuthState:       req.AuthState,
			ExpiresAt:       req.ExpiresAt,
			ExpiryScope:     req.ExpiryScope,
			Encrypt:         req.Encrypt,
			EncryptScope:    req.EncryptScope,
		}
		if req.Content == "" {
			ar.Content = req.URL
			ar.Type = "url"
			ar.SuppliedContent = false
		}
		enqueueCapture(w, r, svc, req.apply(ar), req.SuggestionsFeedback)
	}
}

// CaptureSelection handles POST /api/v1/capture/selection.
// Captures selected text from a web page, linked part-of the page object
// of its URL (a stub when none) or of the object attach_to names (never a
// list: 400 INVALID_REQUEST). A url or source_key of the list-key form
// (service.IsListSourceKey) is 400 INVALID_REQUEST.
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
		var anchor storage.QuoteAnchor
		if req.Anchor != nil {
			// Sent, it must hold an anchor: {} is refused, not dropped.
			if err := req.Anchor.Validate(); err != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "anchor: "+err.Error())
				return
			}
			anchor = *req.Anchor
		}

		req.enqueue(w, r, svc, req.Selection, anchor)
	}
}

// CaptureElement handles POST /api/v1/capture/element.
// Captures the text content of a specific DOM element, linked as a
// selection is.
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

		req.enqueue(w, r, svc, req.Content, storage.QuoteAnchor{})
	}
}

// Error codes of the capture endpoints beside the shared ones.
const (
	// CodePipelineContentConflict: the body supplies content and names a
	// pipeline that fetches the source, which would replace it (422).
	CodePipelineContentConflict = "PIPELINE_CONTENT_CONFLICT"
	// codeAnalyzeFailed and codeListFailed are the capture endpoints' 500s.
	codeAnalyzeFailed = "ANALYZE_FAILED"
	codeListFailed    = "LIST_FAILED"
)

// captureServerError answers a capture endpoint's server-side failure: a
// refused owner-only read is 403 NOT_SHARED; anything else is a 500 with
// code and a generic message, the error itself logged, never echoed.
func captureServerError(w http.ResponseWriter, r *http.Request, code string, err error) {
	if errors.Is(err, storage.ErrRestrictedViewer) && !errors.Is(err, storage.ErrNoViewer) {
		WriteError(w, http.StatusForbidden, CodeNotShared, notSharedMessage)
		return
	}
	slog.ErrorContext(r.Context(), "capture failed", "route", r.Method+" "+r.URL.Path, "code", code, "err", err)
	WriteError(w, http.StatusInternalServerError, code, "internal error")
}

// enqueueCapture runs a browser capture through Analyze and answers 202
// with the job ID; an empty req.Pipeline is routed by the service as on
// /analyze. fb is checked before anything is enqueued (invalid: 400; from
// a caller other than the owner: 403) and recorded once the capture is
// accepted, not again on a replay. A failed record keeps the 202.
func enqueueCapture(w http.ResponseWriter, r *http.Request, svc *service.Service, req service.AnalyzeRequest, fb []service.SuggestionFeedback) {
	if !checkCaptureFeedback(w, r, fb) {
		return
	}
	res, err := svc.AnalyzeSubmission(r.Context(), req)
	if err != nil {
		writeCaptureError(w, r, err)
		return
	}
	recordCaptureFeedback(r, svc, fb, res.Replayed)
	WriteJSON(w, http.StatusAccepted, map[string]string{"job_id": res.ID()})
}

// checkCaptureFeedback checks a capture's suggestions feedback before
// anything is enqueued, writing the refusal and returning false when it
// is invalid (400) or sent by a caller other than the owner (403).
func checkCaptureFeedback(w http.ResponseWriter, r *http.Request, fb []service.SuggestionFeedback) bool {
	if err := service.CheckSuggestionsFeedback(r.Context(), fb); err != nil {
		if errors.Is(err, service.ErrInvalidSuggest) {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return false
		}
		captureServerError(w, r, codeAnalyzeFailed, err)
		return false
	}
	return true
}

// recordCaptureFeedback records fb once a capture is accepted, not again
// when it replayed an earlier one. A failed record is logged.
func recordCaptureFeedback(r *http.Request, svc *service.Service, fb []service.SuggestionFeedback, replayed bool) {
	if replayed {
		return
	}
	if err := svc.RecordSuggestionsFeedback(r.Context(), fb); err != nil {
		slog.WarnContext(r.Context(), "capture: suggestions feedback not recorded",
			"route", r.Method+" "+r.URL.Path, "err_type", feedbackErrType(err))
	}
}

// CodePrincipalRequired is the 403 code of an item capture by a
// restricted caller with no principal (service.ErrItemNoPrincipal).
const CodePrincipalRequired = "PRINCIPAL_REQUIRED"

// writeCaptureError answers a capture submission the service refused.
func writeCaptureError(w http.ResponseWriter, r *http.Request, err error) {
	if writeOwnerOnlyField(w, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrPipelineNotFound):
		WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND", err.Error())
	case errors.Is(err, service.ErrPipelineContentConflict):
		WriteError(w, http.StatusUnprocessableEntity, CodePipelineContentConflict,
			"content was supplied: omit pipeline, or name one that does not fetch the url")
	case errors.Is(err, service.ErrPipelineArchived):
		WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, service.ErrInvalidSubmission):
		// a hint the tag rule refuses, a note or key over its limit, a
		// stance outside the set, an attach_to naming a list
		// (service.ErrAttachTargetIsList), a source_key or url of the
		// reserved list-key form (service.ErrReservedListKey).
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, service.ErrItemNoPrincipal):
		WriteError(w, http.StatusForbidden, CodePrincipalRequired, err.Error())
	case errors.Is(err, service.ErrAttachTargetNotFound):
		// attach_to names an object the caller cannot see (or none).
		WriteError(w, http.StatusNotFound, CodeNotFound, err.Error())
	default:
		captureServerError(w, r, codeAnalyzeFailed, err)
	}
}

// feedbackErrType names the kind of a feedback record failure for the
// log, never its text: the text may carry the submitted values.
func feedbackErrType(err error) string {
	switch {
	case errors.Is(err, storage.ErrNotImplemented):
		return "not_implemented"
	case errors.Is(err, storage.ErrRestrictedViewer), errors.Is(err, storage.ErrNoViewer):
		return "viewer"
	case errors.Is(err, service.ErrInvalidSuggest):
		return "invalid"
	default:
		return "store"
	}
}

// ListRecentCaptures handles GET /api/v1/capture/recent.
// Returns the last 10 URL-sourced jobs (source starting with "http"):
// page captures with or without content, selections and elements. Jobs
// are owner-only: a restricted principal is answered 403 NOT_SHARED.
func ListRecentCaptures(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		jobs, _, err := svc.ListJobs(r.Context(), storage.JobFilter{
			SourcePrefix: "http",
			Limit:        10,
		})
		if err != nil {
			captureServerError(w, r, codeListFailed, err)
			return
		}
		if jobs == nil {
			jobs = []*storage.Job{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"items": jobs, "total": len(jobs)})
	}
}

// capturePreviewRequest is the body for POST /api/v1/capture/preview: a
// URL only. Content is never accepted (unknown fields are refused).
type capturePreviewRequest struct {
	URL      string `json:"url"`
	Pipeline string `json:"pipeline,omitempty"`
}

// CapturePreview handles POST /api/v1/capture/preview: a dry run of the
// server-side fetch a page capture without content would make. Answers
// 200 with the pipeline, the fetch strategy, what would be kept and a
// word estimate; stores no job and no object.
func CapturePreview(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req capturePreviewRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body (url and pipeline only): "+err.Error())
			return
		}
		if req.URL == "" {
			WriteError(w, http.StatusBadRequest, "MISSING_URL", "url is required")
			return
		}
		preview, err := svc.PreviewCapture(r.Context(), req.URL, req.Pipeline)
		if err != nil {
			writePreviewError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, preview)
	}
}

func writePreviewError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidURL):
		WriteError(w, http.StatusBadRequest, "INVALID_URL", err.Error())
	case errors.Is(err, service.ErrPipelineNotFound):
		WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND", err.Error())
	case errors.Is(err, service.ErrPipelineArchived):
		WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, service.ErrPipelineNotPreviewable):
		WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_PREVIEWABLE", err.Error())
	case errors.Is(err, service.ErrFetchBlocked):
		WriteError(w, http.StatusUnprocessableEntity, "FETCH_BLOCKED", err.Error())
	case errors.Is(err, service.ErrFetchTooLarge):
		WriteError(w, http.StatusUnprocessableEntity, "FETCH_TOO_LARGE", err.Error())
	case errors.Is(err, service.ErrFetchFailed):
		WriteError(w, http.StatusBadGateway, "FETCH_FAILED", err.Error())
	default:
		WriteError(w, http.StatusInternalServerError, "PREVIEW_FAILED", err.Error())
	}
}
