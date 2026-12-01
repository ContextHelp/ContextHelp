package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// maxConsolidateBody caps a consolidate request body.
const maxConsolidateBody = 1 << 20

// Consolidate handles POST /api/v1/consolidate: the knowledge set of a
// query, built from the seed search and the claims of the entities it
// names, in every language, with duplicates merged and conflicts kept
// whole. It runs no model but the query embedding, and reads only what
// the caller may see. The body is service.ConsolidateRequest.
//
// A malformed body or an unsupported language is 400 INVALID_REQUEST.
func Consolidate(svc *service.Service, sem retrieval.SemanticSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req service.ConsolidateRequest
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConsolidateBody))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		res, err := svc.Consolidate(r.Context(), req, sem)
		var unavailable *service.SemanticUnavailableError
		switch {
		case err == nil:
			WriteJSON(w, http.StatusOK, res)
		case errors.Is(err, service.ErrInvalidConsolidate), errors.Is(err, service.ErrInvalidFind):
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		case errors.As(err, &unavailable):
			WriteJSON(w, http.StatusUnprocessableEntity, ErrorEnvelope{Error: ErrorBody{
				Code: "SEMANTIC_UNAVAILABLE", Message: unavailable.Error(),
				Details: map[string]any{"status": unavailable.Report.Status},
			}})
		default:
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		}
	}
}
