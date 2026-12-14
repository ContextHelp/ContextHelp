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

// Search handles GET /api/v1/search: one page of the objects an RSQL
// query matches (Service.SearchRSQL). The search is recorded in the
// caller's search history unless history=false, which the response
// confirms with X-Search-History: off.
func Search(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		params := r.URL.Query()
		// profile, when sent, is a focus lens and narrows nothing.
		req := service.SearchRSQLRequest{
			Query:         params.Get("q"),
			Limit:         parseIntDefault(params.Get("limit"), 20),
			Offset:        parseIntDefault(params.Get("offset"), 0),
			Profile:       params.Get("profile"),
			RecordHistory: true,
		}
		if req.Query == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "q parameter is required")
			return
		}
		if params.Has("history") {
			b, err := parseHistoryParam(params.Get("history"))
			if err != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "history must be true or false")
				return
			}
			req.RecordHistory = b
		}
		res, err := svc.SearchRSQL(r.Context(), req)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}
		if !req.RecordHistory {
			w.Header().Set(HeaderSearchHistory, "off")
		}
		WriteJSON(w, http.StatusOK, res)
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
