package http

import (
	"net/http"
	"strconv"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// Search handles RSQL search queries. The search is recorded in the
// caller's search history unless history=false.
func Search(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		if q == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "q parameter is required")
			return
		}
		record := true
		if params := r.URL.Query(); params.Has("history") {
			b, err := strconv.ParseBool(params.Get("history"))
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
		}

		WriteJSON(w, http.StatusOK, map[string]any{
			"data":  results,
			"total": total,
		})
	}
}
