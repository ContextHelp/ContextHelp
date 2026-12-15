package http

import (
	"net/http"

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
}}
