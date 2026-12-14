package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// CaptureItem handles POST /api/v1/capture/item (service.CaptureItem on
// a service.CaptureItemWire; unknown fields are ignored). The item's
// content is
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
		var req service.CaptureItemWire
		if err := json.NewDecoder(analyzeRequestBody(w, r, svc)).Decode(&req); err != nil {
			if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
				WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the analyze limit")
				return
			}
			WriteError(w, http.StatusBadRequest, "BAD_REQUEST", "invalid request body")
			return
		}
		res, err := svc.CaptureItem(r.Context(), req)
		if err != nil {
			writeCaptureError(w, r, err)
			return
		}
		logFeedbackDropped(r, res.FeedbackErr)
		status := http.StatusOK
		if res.Accepted() {
			status = http.StatusAccepted
		}
		WriteJSON(w, status, res)
	}
}

// ListItems handles GET /api/v1/lists/{id}/items (service.ListItems;
// ctxt items): the items of a list object the caller sees, oldest first,
// a page at a time. source keeps only the item stored under that source
// (what an item capture sends as source), so a client can skip items
// already captured. limit is 1 to service.MaxListItemsPage (default
// service.DefaultListItemsPage); cursor is the next_cursor of the
// previous page. A list the caller cannot see is 404 NOT_FOUND, as no
// list at all; an item hidden from the caller is not listed.
func ListItems(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit := 0
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > service.MaxListItemsPage {
				writeParamError(w, badParam("limit", "limit must be 1 to %d", service.MaxListItemsPage))
				return
			}
			limit = n
		}
		res, err := svc.ListItems(r.Context(), chi.URLParam(r, "id"), service.ListItemsQuery{
			Source: q.Get("source"), Cursor: q.Get("cursor"), Limit: limit,
		})
		if err != nil {
			listItemsErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

var listItemsErrors = errorTable{code: codeListFailed, rules: []errorRule{
	paramErrorRule,
	cursorRule("cursor is not one this server handed out"),
	{name: "ErrListNotFound", is: []error{service.ErrListNotFound}, status: http.StatusNotFound, code: CodeNotFound, message: "list not found"},
}}
