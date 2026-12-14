package http

import (
	"errors"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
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
