package http

import (
	"errors"
	"net/http"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// maxPageSourceBytes bounds the source a page lookup names: a URL, not a
// payload.
const maxPageSourceBytes = 8 << 10

// pageCaptureKindSelection is the one kind GET /captures answers: the
// highlights a selection capture left on the page.
const pageCaptureKindSelection = "selection"

// pageCapture is one highlight of GET /captures as a caller other than
// the owner gets it: no note key, no stance key, no stance history key.
type pageCapture struct {
	ObjectID  string              `json:"object_id"`
	Anchor    storage.QuoteAnchor `json:"anchor"`
	CreatedAt time.Time           `json:"created_at"`
}

// ownerPageCapture is a highlight as the owner gets it: the note, the
// stance and its history always present ("", null and [] when none).
type ownerPageCapture struct {
	pageCapture
	Note          string                 `json:"note"`
	Stance        *storage.Stance        `json:"stance"`
	StanceHistory []storage.StanceChange `json:"stance_history"`
}

// PageCaptures handles GET /api/v1/captures?source=<url>&kind=selection:
// the highlight captures of a page the caller sees (service.PageHighlights),
// oldest first, a page of at most service.MaxPageHighlights.
// next_cursor is an opaque string while more follow, null on the last
// page; sent back as cursor with the same source it returns the next
// page (as GET /lists/{id}/items). A cursor is a position only: every
// page re-applies the lookup rules and the caller's own view. A cursor
// not handed out for that source is 400 INVALID_PARAM naming cursor.
// source is the page's canonical URL, matched exactly against
// the objects' source or source_key, or as the prefix of a selection's
// key (<source>#sel:<hash>): a selection keeps the tab URL as it was in
// its source, tracking keys and fragment included. kind, when
// sent, must be selection. The lookup never records search history, so
// it always answers X-Search-History: off; history, when sent, must be a
// boolean, as on GET /search.
func PageCaptures(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		source := q.Get("source")
		switch {
		case source == "":
			writeParamError(w, badParam("source", "source is required"))
			return
		case len(source) > maxPageSourceBytes:
			writeParamError(w, badParam("source", "source is %d bytes, the limit is %d", len(source), maxPageSourceBytes))
			return
		case q.Has("kind") && q.Get("kind") != pageCaptureKindSelection:
			writeParamError(w, badParam("kind", "kind must be selection"))
			return
		}
		if q.Has("history") {
			if _, err := parseHistoryParam(q.Get("history")); err != nil {
				writeParamError(w, badParam("history", "history must be true or false"))
				return
			}
		}
		hs, next, err := svc.PageHighlights(r.Context(), source, q.Get("cursor"))
		if errors.Is(err, service.ErrInvalidCursor) {
			writeParamError(w, badParam("cursor", "cursor is not one this server handed out for this source"))
			return
		}
		if err != nil {
			captureServerError(w, r, codeListFailed, err)
			return
		}
		w.Header().Set(HeaderSearchHistory, "off")
		data := make([]any, 0, len(hs))
		for _, h := range hs {
			pc := pageCapture{ObjectID: h.ObjectID, Anchor: h.Anchor, CreatedAt: h.CreatedAt.UTC()}
			if h.Owner {
				hist := h.StanceHistory
				if hist == nil {
					hist = []storage.StanceChange{}
				}
				data = append(data, ownerPageCapture{pageCapture: pc, Note: h.Note, Stance: h.Stance, StanceHistory: hist})
				continue
			}
			data = append(data, pc)
		}
		body := map[string]any{"data": data, "total": len(data), "next_cursor": nil}
		if next != "" {
			body["next_cursor"] = next
		}
		WriteJSON(w, http.StatusOK, body)
	}
}
