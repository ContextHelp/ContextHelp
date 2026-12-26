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

// CapturePage handles POST /api/v1/capture/page (service.SubmitCapture
// on a service.CapturePageWire). With content, the client-extracted page
// text is ingested as is, type text under the URL as source, whatever it
// looks like (never fetched); without, the server fetches the URL on the
// url.* pipeline routing picks for it. A source_key naming the page
// object of the URL (a stub included) updates it in place; without one
// the capture is its own object. Unknown body fields are ignored.
func CapturePage(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.CapturePageWire
		if !decodeCaptureBody(w, r, svc, &req) {
			return
		}
		submitCapture(w, r, svc, req)
	}
}

// CaptureSelection handles POST /api/v1/capture/selection
// (service.SubmitCapture on a service.CaptureSelectionWire). Captures
// selected text from a web page, linked part-of the page object of its
// URL (a stub when none) or of the object attach_to names (never a list:
// 400 INVALID_REQUEST). A url or source_key of the list-key form
// (service.IsListSourceKey) is 400 INVALID_REQUEST.
func CaptureSelection(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.CaptureSelectionWire
		if !decodeCaptureBody(w, r, svc, &req) {
			return
		}
		submitCapture(w, r, svc, req)
	}
}

// CaptureElement handles POST /api/v1/capture/element
// (service.SubmitCapture on a service.CaptureElementWire). Captures one
// or more DOM elements (elements[]: selector, content, heading?) as one
// object, linked as a selection is. The body is decoded strictly
// (service.DecodeCaptureElementWire): a key it does not take, in another
// case included, or a null element is 400 INVALID_REQUEST naming it in
// details. No elements is 400 MISSING_ELEMENTS,
// an element without a selector 400 MISSING_SELECTOR, one with blank
// content 400 MISSING_CONTENT; any other refused element (limits,
// characters, a repeated selector, a heading on an encrypted or
// logged-in capture) 400 INVALID_REQUEST naming its index. The body is
// read up to service.MaxCaptureElementBodyBytes on every instance (or
// the analyze limit where lower); past it is 413 PAYLOAD_TOO_LARGE.
func CaptureElement(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(elementRequestBody(w, r, svc))
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the element capture limit")
			return
		}
		if err != nil {
			writeBodyReadError(w, err)
			return
		}
		req, err := service.DecodeCaptureElementWire(data)
		switch {
		case errors.Is(err, service.ErrCaptureBodyMalformed):
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
			return
		case err != nil:
			writeCaptureError(w, r, err)
			return
		}
		submitCapture(w, r, svc, req)
	}
}

// elementRequestBody is the element capture body, read up to
// service.MaxCaptureElementBodyBytes on every instance, or the analyze
// body limit (analyzeRequestBody) where that is lower.
func elementRequestBody(w http.ResponseWriter, r *http.Request, svc *service.Service) io.Reader {
	limit := int64(service.MaxCaptureElementBodyBytes)
	if analyze := svc.AnalyzeBodyLimit(); analyze > 0 && analyze < limit {
		limit = analyze
	}
	return http.MaxBytesReader(w, r.Body, limit)
}

// decodeCaptureBody decodes a capture body into req, read up to the
// analyze body limit (analyzeRequestBody). Over it is 413
// PAYLOAD_TOO_LARGE; any other decode failure 400 BAD_REQUEST. It
// reports whether req holds the body.
func decodeCaptureBody(w http.ResponseWriter, r *http.Request, svc *service.Service, req any) bool {
	err := json.NewDecoder(analyzeRequestBody(w, r, svc)).Decode(req)
	if err == nil {
		return true
	}
	writeBodyReadError(w, err)
	return false
}

// writeBodyReadError answers a capture body that could not be read or
// decoded: over the analyze limit 413 PAYLOAD_TOO_LARGE, else 400
// BAD_REQUEST.
func writeBodyReadError(w http.ResponseWriter, err error) {
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the analyze limit")
		return
	}
	WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
}

// submitCapture runs one capture through the service and answers 202
// with its job ID, or the refusal.
func submitCapture(w http.ResponseWriter, r *http.Request, svc *service.Service, req service.CaptureWire) {
	res, err := svc.SubmitCapture(r.Context(), req)
	if err != nil {
		writeCaptureError(w, r, err)
		return
	}
	logFeedbackDropped(r, res.FeedbackErr)
	status := http.StatusAccepted
	if res.Deduplicated != "" || res.Status != "" || res.Resubmit != "" {
		status = http.StatusOK
	}
	WriteJSON(w, status, res)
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
// code and the generic message, the error logged at debug only, never
// echoed (see errorTable.write).
func captureServerError(w http.ResponseWriter, r *http.Request, code string, err error) {
	errorTable{code: code}.write(w, r, err)
}

// logFeedbackDropped logs a capture's suggestions feedback that was not
// recorded after the capture was accepted: its kind only, never its
// text, which may carry the submitted values.
func logFeedbackDropped(r *http.Request, err error) {
	if err == nil {
		return
	}
	slog.WarnContext(r.Context(), "capture: suggestions feedback not recorded",
		"route", logRoute(r), "err_type", feedbackErrType(err))
}

// CodePrincipalRequired is the 403 code of an item capture by a
// restricted caller with no principal (service.ErrItemNoPrincipal).
const CodePrincipalRequired = "PRINCIPAL_REQUIRED"

// writeCaptureError answers a capture submission the service refused.
func writeCaptureError(w http.ResponseWriter, r *http.Request, err error) {
	if writeOwnerOnlyField(w, err) || writeElementRefusal(w, err) || writeFieldRefusal(w, err) || writeAdmissionRefusal(w, err) {
		return
	}
	switch {
	case errors.Is(err, service.ErrCaptureMissingURL):
		WriteError(w, http.StatusBadRequest, "MISSING_URL", err.Error())
	case errors.Is(err, service.ErrCaptureMissingSelection):
		WriteError(w, http.StatusBadRequest, "MISSING_SELECTION", err.Error())
	case errors.Is(err, service.ErrCaptureMissingContent):
		WriteError(w, http.StatusBadRequest, "MISSING_CONTENT", err.Error())
	case errors.Is(err, service.ErrCaptureMissingList):
		WriteError(w, http.StatusBadRequest, "MISSING_LIST", err.Error())
	case errors.Is(err, service.ErrInvalidSuggest):
		// invalid suggestions feedback, refused before anything is
		// enqueued.
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, service.ErrPipelineNotFound):
		WriteError(w, http.StatusUnprocessableEntity, "PIPELINE_NOT_FOUND", err.Error())
	case errors.Is(err, service.ErrPipelineContentConflict):
		WriteError(w, http.StatusUnprocessableEntity, CodePipelineContentConflict,
			"content was supplied: omit pipeline, or name one that does not fetch the url")
	case errors.Is(err, service.ErrPipelineArchived):
		WriteError(w, http.StatusConflict, "CONFLICT", err.Error())
	case errors.Is(err, storage.ErrSourceErased):
		WriteError(w, http.StatusGone, codeSourceErased, err.Error())
	case errors.Is(err, service.ErrInvalidSubmission):
		// a hint the tag rule refuses, a note or key over its limit, a
		// stance outside the set, an empty anchor, a refused element, an item with
		// source_key or attach_to, an attach_to naming a list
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

// ListRecentCaptures handles GET /api/v1/capture/recent
// (service.RecentCaptures): the last 10 URL-sourced jobs. Jobs are
// owner-only: a restricted principal is answered 403 NOT_SHARED.
func ListRecentCaptures(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := svc.RecentCaptures(r.Context())
		if err != nil {
			captureServerError(w, r, codeListFailed, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// CapturePreview handles POST /api/v1/capture/preview
// (service.PreviewCapture on a service.CapturePreviewWire; unknown fields
// are refused, 400 BAD_REQUEST): a dry run of the
// server-side fetch a page capture without content would make. Answers
// 200 with the pipeline, the fetch strategy, what would be kept and a
// word estimate; stores no job and no object.
func CapturePreview(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.CapturePreviewWire
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body (url and pipeline only): "+err.Error())
			return
		}
		preview, err := svc.PreviewCapture(r.Context(), req)
		if err != nil {
			previewErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, preview)
	}
}

// fetchFailedMessage is the message of POST /capture/preview's 502
// FETCH_FAILED.
const fetchFailedMessage = "fetching the source failed"

// previewErrors is POST /capture/preview's error table.
var previewErrors = errorTable{code: "PREVIEW_FAILED", rules: []errorRule{
	{name: "ErrCaptureMissingURL", is: []error{service.ErrCaptureMissingURL}, status: http.StatusBadRequest, code: "MISSING_URL"},
	{name: "ErrInvalidURL", is: []error{service.ErrInvalidURL}, status: http.StatusBadRequest, code: "INVALID_URL"},
	{name: "ErrPipelineNotFound", is: []error{service.ErrPipelineNotFound}, status: http.StatusUnprocessableEntity, code: "PIPELINE_NOT_FOUND"},
	{name: "ErrPipelineArchived", is: []error{service.ErrPipelineArchived}, status: http.StatusConflict, code: "CONFLICT"},
	{name: "ErrPipelineNotPreviewable", is: []error{service.ErrPipelineNotPreviewable}, status: http.StatusUnprocessableEntity, code: "PIPELINE_NOT_PREVIEWABLE"},
	{name: "ErrFetchBlocked", is: []error{service.ErrFetchBlocked}, status: http.StatusUnprocessableEntity, code: "FETCH_BLOCKED"},
	{name: "ErrFetchTooLarge", is: []error{service.ErrFetchTooLarge}, status: http.StatusUnprocessableEntity, code: "FETCH_TOO_LARGE"},
	{name: "ErrFetchFailed", is: []error{service.ErrFetchFailed}, status: http.StatusBadGateway, code: "FETCH_FAILED", message: fetchFailedMessage},
}}

// writeFieldRefusal answers a request refused for one field as a whole
// (service.FieldRefusal: a resubmit whose merge would take the capture's
// note or tags past the limit) with 400 INVALID_REQUEST, details.field
// naming the field, and reports whether it did.
func writeFieldRefusal(w http.ResponseWriter, err error) bool {
	var ref service.FieldRefusal
	if !errors.As(err, &ref) {
		return false
	}
	writeErrorDetails(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error(), map[string]any{"field": ref.Field})
	return true
}

// writeElementRefusal answers a refused element capture body
// (service.ElementRefusal) with 400 and its code (MISSING_ELEMENTS,
// MISSING_SELECTOR, MISSING_CONTENT, else INVALID_REQUEST), details.field
// naming the field and details.index the element (absent when the whole
// list is refused), and reports whether it did.
func writeElementRefusal(w http.ResponseWriter, err error) bool {
	var ref service.ElementRefusal
	if !errors.As(err, &ref) {
		return false
	}
	code := "INVALID_REQUEST"
	switch {
	case errors.Is(err, service.ErrCaptureMissingElements):
		code = "MISSING_ELEMENTS"
	case errors.Is(err, service.ErrCaptureMissingSelector):
		code = "MISSING_SELECTOR"
	case errors.Is(err, service.ErrCaptureMissingContent):
		code = "MISSING_CONTENT"
	}
	details := map[string]any{"field": ref.Field}
	if ref.Index >= 0 {
		details["index"] = ref.Index
	}
	writeErrorDetails(w, http.StatusBadRequest, code, err.Error(), details)
	return true
}
