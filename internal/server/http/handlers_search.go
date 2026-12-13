package http

import (
	"fmt"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// HeaderSearchHistory is the response header GET /search and POST /find
// set to "off" when the caller asked not to record the search. Servers
// that predate the opt-out ignore it and record, so a client treats a
// missing header as recorded.
const HeaderSearchHistory = "X-Search-History"

// Search handles RSQL search queries. The search is recorded in the
// caller's search history unless history=false, which the response
// confirms with X-Search-History: off.
func Search(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		if q == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "q parameter is required")
			return
		}
		record := true
		if params := r.URL.Query(); params.Has("history") {
			b, err := parseHistoryParam(params.Get("history"))
			if err != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "history must be true or false")
				return
			}
			record = b
		}

		limit := parseIntDefault(r.URL.Query().Get("limit"), 20)
		offset := parseIntDefault(r.URL.Query().Get("offset"), 0)
		// profile, when sent, is a focus lens and narrows nothing.
		results, total, err := svc.SearchObjects(r.Context(), q, limit, offset)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}

		if record {
			svc.RecordSearchHistory(r.Context(), q, r.URL.Query().Get("profile"), "rsql", len(results))
		} else {
			w.Header().Set(HeaderSearchHistory, "off")
		}

		WriteJSON(w, http.StatusOK, map[string]any{
			"data":  results,
			"total": total,
		})
	}
}

// parseHistoryParam accepts exactly true, false, 1 and 0.
func parseHistoryParam(v string) (bool, error) {
	switch v {
	case queryTrue, "1":
		return true, nil
	case "false", "0":
		return false, nil
	}
	return false, fmt.Errorf("invalid history value %q", v)
}
