package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// pageCaptureKindSelection is the one kind GET /captures answers: the
// highlights a selection capture left on the page.
const pageCaptureKindSelection = "selection"

// PageCaptures handles GET /api/v1/captures?source=<url>&kind=selection
// (service.PageHighlights; ctxt capture highlights): the highlight
// captures of a page the caller sees, oldest first, a page of at most
// service.MaxPageHighlights. The owner's rows carry note, stance and
// stance history; anyone else's carry none of the three keys
// (service.PageHighlight). next_cursor is an opaque string while more
// follow, null on the last page; sent back as cursor with the same
// source it returns the next page (as GET /lists/{id}/items). A cursor
// is a position only: every page re-applies the lookup rules and the
// caller's own view. A cursor not handed out for that source is 400
// INVALID_PARAM naming cursor. source is the page's canonical URL,
// matched exactly against the objects' source or source_key, or as the
// prefix of a selection's key (<source>#sel:<hash>): a selection keeps
// the tab URL as it was in its source, tracking keys and fragment
// included. kind, when sent, must be selection. The lookup never records
// search history, so it always answers X-Search-History: off; history,
// when sent, must be a boolean, as on GET /search.
func PageCaptures(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("kind") && q.Get("kind") != pageCaptureKindSelection {
			writeParamError(w, badParam("kind", "kind must be selection"))
			return
		}
		if q.Has("history") {
			if _, err := parseHistoryParam(q.Get("history")); err != nil {
				writeParamError(w, badParam("history", "history must be true or false"))
				return
			}
		}
		res, err := svc.PageHighlights(r.Context(), q.Get("source"), q.Get("cursor"))
		if err != nil {
			pageCapturesErrors.write(w, r, err)
			return
		}
		w.Header().Set(HeaderSearchHistory, "off")
		WriteJSON(w, http.StatusOK, res)
	}
}

// paramErrorRule answers a value the service refused before reading
// (service.ParamError) as 400 INVALID_PARAM naming it.
var paramErrorRule = errorRule{
	name: "ParamError",
	as: func(err error) bool {
		var pe *service.ParamError
		return errors.As(err, &pe)
	},
	write: func(w http.ResponseWriter, err error) {
		var pe *service.ParamError
		errors.As(err, &pe)
		writeParamError(w, badParam(pe.Param, "%s", pe.Msg))
	},
}

// cursorRule answers ErrInvalidCursor as 400 INVALID_PARAM naming
// cursor, with msg.
func cursorRule(msg string) errorRule {
	return errorRule{name: "ErrInvalidCursor", is: []error{service.ErrInvalidCursor},
		write: func(w http.ResponseWriter, _ error) { writeParamError(w, badParam("cursor", "%s", msg)) }}
}

var pageCapturesErrors = errorTable{code: codeListFailed, rules: []errorRule{
	paramErrorRule,
	cursorRule("cursor is not one this server handed out for this source"),
}}

// pageNoteRequest is the body of PATCH /captures/note: the page's
// canonical URL and its new set note ("" clears it). note is required.
type pageNoteRequest struct {
	Source string  `json:"source"`
	Note   *string `json:"note"`
}

// SetPageNote handles PATCH /api/v1/captures/note (service.SetPageNote;
// ctxt edit --page): it replaces the set note of a page's highlights
// and answers {"source", "note", "version"} as stored ("" once cleared),
// with the version as the ETag. With If-Match (the
// version, as the ETag or GET /captures set_note_version carries it)
// the write applies only while the note is still at that version:
// otherwise 412 PRECONDITION_FAILED naming the current version, and
// nothing is written. The set note is owner-private: a restricted
// principal is refused with 403 OWNER_ONLY_FIELD naming note and
// nothing is written. A missing or oversized source is 400
// INVALID_PARAM naming source; a missing or non-string note, an unknown
// field or a malformed If-Match, 400 INVALID_REQUEST; a page with no
// highlight is 404 NOT_FOUND; a page under an active hold (the page
// key or any capture of the page), 409 hold_in_force, nothing written;
// a sealed set note (the page has an
// encrypted capture, or its note was sealed before) while the key is
// unavailable, 503 KEY_UNAVAILABLE, naming no content.
func SetPageNote(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ifVersion, err := parseIfMatch(r)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}
		var req pageNoteRequest
		if !decodeStrict(w, r, &req) {
			return
		}
		if req.Note == nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "note is required: a string, \"\" clears it")
			return
		}
		res, err := svc.SetPageNote(r.Context(), req.Source, *req.Note, ifVersion)
		if err != nil {
			pageNoteErrors.write(w, r, err)
			return
		}
		setVersionETag(w, res.Version)
		WriteJSON(w, http.StatusOK, res)
	}
}

var pageNoteErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "PageNoteChangedError", as: func(err error) bool {
		var changed *service.PageNoteChangedError
		return errors.As(err, &changed)
	}, write: writePageNoteChanged},
	ownerOnlyFieldRule,
	paramErrorRule,
	{name: "ErrInvalidPatch", is: []error{service.ErrInvalidPatch}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrObjectHeld", is: []error{storage.ErrObjectHeld}, status: http.StatusConflict, code: "hold_in_force", message: "the page or a capture of it is under an active hold: its set note cannot change until the hold is released; nothing was written"},
	{name: "ErrNotFound", is: []error{storage.ErrNotFound}, status: http.StatusNotFound, code: CodeNotFound, message: "no highlight on the page"},
	{name: "ErrUnavailable", is: []error{keys.ErrUnavailable}, status: http.StatusServiceUnavailable, code: "KEY_UNAVAILABLE", message: "the page's set note is sealed and the key is unavailable: nothing was written"},
}}

// writePageNoteChanged answers a stale If-Match on the set note: 412
// naming the current version in details and the ETag.
func writePageNoteChanged(w http.ResponseWriter, err error) {
	var changed *service.PageNoteChangedError
	errors.As(err, &changed)
	setVersionETag(w, changed.Current)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusPreconditionFailed)
	// Past WriteHeader, a failed encode has no recipient (see WriteError).
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{Error: ErrorBody{
		Code: "PRECONDITION_FAILED", Message: changed.Error(),
		Details: map[string]any{"version": changed.Current},
	}})
}
