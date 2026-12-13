package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// captureItemRequest is the body for POST /api/v1/capture/item: one item
// of a list or grid. source is the item's normalized link; without one
// the server keys the item on the list URL and its content
// (service.ItemSource). The item's own source key is its source, so
// source_key is refused, and it is linked to its list, so attach_to is
// refused.
type captureItemRequest struct {
	Content      string             `json:"content"`
	Fields       service.ItemFields `json:"fields"`
	Source       string             `json:"source,omitempty"`
	List         *service.ItemList  `json:"list"`
	Pipeline     string             `json:"pipeline,omitempty"`
	AuthState    string             `json:"auth_state,omitempty"`
	ExpiresAt    *time.Time         `json:"expires_at,omitempty"`
	ExpiryScope  string             `json:"expiry_scope,omitempty"`
	Encrypt      bool               `json:"encrypt,omitempty"`
	EncryptScope string             `json:"encrypt_scope,omitempty"`
	captureSubmission
}

// CaptureItem handles POST /api/v1/capture/item. The item's content is
// ingested as supplied text, under its link as source (the list URL
// without one), titled by its title field, and linked into the list
// object of (list.url, list.query), created on the first item.
//
// A restricted caller's list is its own (service.ListSourceKey), so the
// answer never depends on whether someone else captured the same list.
// The body is bounded by the analyze limit, as /analyze's is.
//
// A new item answers 202 {job_id, list_id}. An item the caller already
// sees under the same source answers 200 {object_id, list_id}: nothing
// is enqueued, the stored item is linked into the list. list_id is
// omitted only when the caller's own list key is held by an object it
// cannot see (its shares do not show the list it created) or by one that
// is not a list. An item source of the list-key form is 400
// INVALID_REQUEST.
func CaptureItem(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req captureItemRequest
		if err := json.NewDecoder(analyzeRequestBody(w, r, svc)).Decode(&req); err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the analyze limit")
				return
			}
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
			return
		}
		switch {
		case req.Content == "":
			WriteError(w, http.StatusBadRequest, "MISSING_CONTENT", "content is required")
			return
		case req.List == nil || req.List.URL == "":
			WriteError(w, http.StatusBadRequest, "MISSING_LIST", "list.url is required")
			return
		case req.SourceKey != "":
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "source_key is not accepted on an item: send source")
			return
		case req.AttachTo != "":
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "attach_to is not accepted on an item: it is linked to its list")
			return
		}
		if !checkCaptureFeedback(w, r, req.SuggestionsFeedback) {
			return
		}
		source := req.Fields.Link
		if source == "" {
			source = req.List.URL
		}
		ar := req.apply(service.AnalyzeRequest{
			Content:         req.Content,
			Type:            "text",
			SuppliedContent: true,
			Pipeline:        req.Pipeline,
			Source:          source,
			SourceTitle:     req.Fields.Title,
			AuthState:       req.AuthState,
			ExpiresAt:       req.ExpiresAt,
			ExpiryScope:     req.ExpiryScope,
			Encrypt:         req.Encrypt,
			EncryptScope:    req.EncryptScope,
		})
		res, err := svc.CaptureItem(r.Context(), ar, service.ItemCapture{
			Source: req.Source, Fields: req.Fields, List: *req.List,
		})
		if err != nil {
			writeCaptureError(w, r, err)
			return
		}
		recordCaptureFeedback(r, svc, req.SuggestionsFeedback, res.Replayed || res.Existing)
		out := map[string]string{}
		if res.ListID != "" {
			out["list_id"] = res.ListID
		}
		if res.JobID == "" {
			out["object_id"] = res.ObjectID
			WriteJSON(w, http.StatusOK, out)
			return
		}
		out["job_id"] = res.JobID
		WriteJSON(w, http.StatusAccepted, out)
	}
}

// ListItems handles GET /api/v1/lists/{id}/items: the items of a list
// object the caller sees, oldest first, a page at a time. source keeps
// only the item stored under that source (what an item capture sends as
// source), so a client can skip items already captured. limit is 1 to
// service.MaxListItemsPage (default service.DefaultListItemsPage);
// cursor is the next_cursor of the previous page. A list the caller
// cannot see is 404 NOT_FOUND, as no list at all; an item hidden from
// the caller is not listed.
func ListItems(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		source := q.Get("source")
		if len(source) > maxPageSourceBytes {
			writeParamError(w, badParam("source", "source is %d bytes, the limit is %d", len(source), maxPageSourceBytes))
			return
		}
		limit := 0
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > service.MaxListItemsPage {
				writeParamError(w, badParam("limit", "limit must be 1 to %d", service.MaxListItemsPage))
				return
			}
			limit = n
		}
		items, next, err := svc.ListItems(r.Context(), chi.URLParam(r, "id"), service.ListItemsQuery{
			Source: source, Cursor: q.Get("cursor"), Limit: limit,
		})
		switch {
		case errors.Is(err, service.ErrInvalidCursor):
			writeParamError(w, badParam("cursor", "cursor is not one this server handed out"))
			return
		case errors.Is(err, service.ErrListNotFound):
			WriteError(w, http.StatusNotFound, CodeNotFound, "list not found")
			return
		case err != nil:
			captureServerError(w, r, codeListFailed, err)
			return
		}
		body := map[string]any{"data": items, "next_cursor": nil}
		if next != "" {
			body["next_cursor"] = next
		}
		WriteJSON(w, http.StatusOK, body)
	}
}
