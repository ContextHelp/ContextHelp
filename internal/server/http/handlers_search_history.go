package http

import (
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ListSearchHistory handles GET /api/v1/search-history
func ListSearchHistory(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		filter := storage.SearchHistoryFilter{
			ProfileID: q.Get("profile_id"),
			Limit:     parseIntDefault(q.Get("limit"), 50),
			Offset:    parseIntDefault(q.Get("offset"), 0),
		}
		results, err := svc.ListSearchHistory(r.Context(), filter)
		if err != nil {
			writeSearchStateError(w, r, err, "search history entries")
			return
		}
		if results == nil {
			results = []*storage.SearchHistoryEntry{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": results})
	}
}

// ClearSearchHistory handles DELETE /api/v1/search-history: the caller's
// own history, the owner's included, one profile's with profile_id,
// otherwise all of it. all_principals=true clears every principal's
// history; it is the owner's alone (403 for anyone else).
func ClearSearchHistory(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := service.HistoryClear{ProfileID: q.Get("profile_id")}
		if q.Has("all_principals") {
			all, err := parseHistoryParam(q.Get("all_principals"))
			if err != nil {
				writeParamError(w, badParam("all_principals", "all_principals must be true or false"))
				return
			}
			req.AllPrincipals = all
		}
		if err := svc.ClearSearchHistory(r.Context(), req); err != nil {
			writeSearchStateError(w, r, err, "search history entries")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
