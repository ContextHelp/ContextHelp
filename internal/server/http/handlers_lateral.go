package http

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// AddLateralCandidate handles POST /api/v1/lateral/candidates: record a
// lateral discovery outcome, a probationary candidate with its
// discovered_by edge or, for a candidate whose identity is already known,
// a refers_to_canonical edge to the entity. Owner only. 201 for a new
// candidate or edge, 200 when the identity key already had a candidate.
func AddLateralCandidate(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.LateralCandidateRequest
		if !decodeStrict(w, r, &req) {
			return
		}
		res, err := svc.AddLateralCandidate(r.Context(), req)
		if err != nil {
			lateralCandidateErrors.write(w, r, err)
			return
		}
		status := http.StatusCreated
		if res.Existing {
			status = http.StatusOK
		}
		WriteJSON(w, status, res)
	}
}

// lateralCandidateErrors is POST /lateral/candidates' error table.
var lateralCandidateErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidLateralCandidate", is: []error{service.ErrInvalidLateralCandidate}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "ErrNotFound", is: []error{storage.ErrNotFound}, status: http.StatusNotFound, code: CodeNotFound},
	// A promotion that would overwrite an entity or move an identity key.
	{name: "ErrAlreadyExists", is: []error{storage.ErrAlreadyExists}, status: http.StatusConflict, code: "CONFLICT"},
}}

// PromoteLateralCandidate handles POST /api/v1/lateral/candidates/{id}/promote:
// promote a probationary candidate to an entity carrying its identity key.
// Owner only. 201 for a new entity, 200 when already promoted.
func PromoteLateralCandidate(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := svc.PromoteLateralCandidate(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			lateralCandidateErrors.write(w, r, err)
			return
		}
		status := http.StatusCreated
		if res.Existing {
			status = http.StatusOK
		}
		WriteJSON(w, status, res)
	}
}

// ListLateralCandidates handles GET /api/v1/lateral/candidates?state=&min_discoveries=&limit=&after=:
// the candidates in a state with at least that many distinct discoveries,
// oldest first, with the facts a promotion policy reads, and the cursor
// ("next", empty at the end) to pass as after. A bad number, an unknown
// state or a cursor this list did not return is a 400. Owner only.
func ListLateralCandidates(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		query := service.LateralCandidateQuery{State: q.Get("state"), After: q.Get("after")}
		for name, dst := range map[string]*int{"min_discoveries": &query.MinDiscoveries, "limit": &query.Limit} {
			if v := q.Get(name); v != "" {
				n, err := strconv.Atoi(v)
				if err != nil {
					WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", name+" must be a number")
					return
				}
				*dst = n
			}
		}
		list, next, err := svc.ListLateralCandidates(r.Context(), query)
		if err != nil {
			lateralCandidateErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": list, "next": next})
	}
}
