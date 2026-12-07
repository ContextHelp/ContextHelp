package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// maxConsolidateBody caps a consolidate request body.
const maxConsolidateBody = 1 << 20

// scopeStrings accepts either a JSON string or an array of JSON strings so
// REST callers can pass singular "collection"/"object" alongside plural
// "collections"/"objects" while service and dpkmsclient wire structs stay
// strictly field-for-field identical.
type scopeStrings []string

func (s *scopeStrings) UnmarshalJSON(b []byte) error {
	if bytes.Equal(bytes.TrimSpace(b), []byte("null")) {
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err == nil {
		*s = []string{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(b, &many); err == nil {
		*s = many
		return nil
	}
	return fmt.Errorf("must be a string or array of strings")
}

type consolidateHTTPRequest struct {
	service.ConsolidateRequest
	Collection scopeStrings `json:"collection,omitempty"`
	Object     scopeStrings `json:"object,omitempty"`
}

func mergeScopeStrings(singular scopeStrings, plural []string) []string {
	if len(singular) == 0 {
		return plural
	}
	out := make([]string, 0, len(singular)+len(plural))
	out = append(out, singular...)
	out = append(out, plural...)
	return out
}

// Consolidate handles POST /api/v1/consolidate: the knowledge set of a
// query, built from the seed search and the claims of the entities it
// names, in every language, with duplicates merged and conflicts kept
// whole. It runs no model but the query embedding, and reads only what
// the caller may see. The body is service.ConsolidateRequest (plus optional
// singular "collection" / "object" aliases).
//
// A malformed body or an unsupported language is 400 INVALID_REQUEST.
func Consolidate(svc *service.Service, sem retrieval.SemanticSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var wire consolidateHTTPRequest
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxConsolidateBody))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&wire); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		req := wire.ConsolidateRequest
		req.Collections = mergeScopeStrings(wire.Collection, req.Collections)
		req.Objects = mergeScopeStrings(wire.Object, req.Objects)
		res, err := svc.Consolidate(r.Context(), req, sem)
		var unavailable *service.SemanticUnavailableError
		switch {
		case err == nil:
			WriteJSON(w, http.StatusOK, res)
		case errors.Is(err, service.ErrInvalidConsolidate), errors.Is(err, service.ErrInvalidFind):
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		case errors.Is(err, service.ErrAmbiguousCollection):
			WriteError(w, http.StatusConflict, CodeAmbiguousCollection, err.Error())
		case errors.Is(err, storage.ErrNotFound):
			WriteError(w, http.StatusNotFound, CodeNotFound, err.Error())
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
