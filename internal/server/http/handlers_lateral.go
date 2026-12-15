package http

import (
	"net/http"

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

// ListLateralCandidates handles GET /api/v1/lateral/candidates?state=&min_discoveries=&limit=:
// the candidates in a state with at least that many distinct discoveries,
// oldest first, with the facts a promotion policy reads. Owner only.
func ListLateralCandidates(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		list, err := svc.ListLateralCandidates(r.Context(), service.LateralCandidateQuery{
			State:          q.Get("state"),
			MinDiscoveries: parseIntDefault(q.Get("min_discoveries"), 0),
			Limit:          parseIntDefault(q.Get("limit"), 0),
		})
		if err != nil {
			lateralCandidateErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": list})
	}
}
