package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// maxComposeBody caps a compose request body.
const maxComposeBody = 1 << 20

// Error codes of POST /api/v1/compose beyond INVALID_REQUEST.
const (
	// CodeNoWriter: no language model is configured or it is unavailable.
	CodeNoWriter = "NO_WRITER"
	// CodeComposeLocalOnly: knowledge.compose.local_only forbids the
	// configured hosted model.
	CodeComposeLocalOnly = "COMPOSE_LOCAL_ONLY"
	// CodeComposeHostedDenied: a hosted writer for a viewer who is not
	// the owner.
	CodeComposeHostedDenied = "COMPOSE_HOSTED_DENIED"
	// CodeComposeUnpriced: a hosted model with no catalog price.
	CodeComposeUnpriced = "COMPOSE_UNPRICED"
	// CodeComposeBudget: the estimate or the spend is over the budget.
	CodeComposeBudget = "COMPOSE_BUDGET"
)

type composeHTTPRequest struct {
	service.ComposeRequest
	Collection scopeStrings `json:"collection,omitempty"`
	Object     scopeStrings `json:"object,omitempty"`
}

// Compose handles POST /api/v1/compose: the knowledge set of a query,
// written for a person as one of eight structures in the instance's
// language, each statement credited to its original passage, quoted in the
// language it was written in. It writes nothing; it calls the instance's
// language model, and reads only what the caller may see. The body is
// service.ComposeRequest (plus optional singular "collection" / "object"
// aliases); with dry_run it plans and prices the request without a model call.
func Compose(svc *service.Service, sem retrieval.SemanticSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var wire composeHTTPRequest
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxComposeBody))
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
		req := wire.ComposeRequest
		req.Collections = mergeScopeStrings(wire.Collection, req.Collections)
		req.Objects = mergeScopeStrings(wire.Object, req.Objects)
		res, err := svc.ComposeAbout(r.Context(), req, sem)
		var unavailable *service.SemanticUnavailableError
		switch {
		case err == nil:
			WriteJSON(w, http.StatusOK, res)
		case errors.Is(err, service.ErrInvalidCompose), errors.Is(err, service.ErrInvalidFind), errors.Is(err, service.ErrInvalidConsolidate):
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		case errors.Is(err, service.ErrAmbiguousCollection):
			WriteError(w, http.StatusConflict, CodeAmbiguousCollection, err.Error())
		case errors.Is(err, storage.ErrNotFound):
			WriteError(w, http.StatusNotFound, CodeNotFound, err.Error())
		case errors.Is(err, service.ErrComposeNoWriter):
			WriteError(w, http.StatusServiceUnavailable, CodeNoWriter, err.Error())
		case errors.Is(err, service.ErrComposeLocalOnly):
			WriteError(w, http.StatusServiceUnavailable, CodeComposeLocalOnly, err.Error())
		case errors.Is(err, service.ErrComposeHostedDenied):
			WriteError(w, http.StatusForbidden, CodeComposeHostedDenied, err.Error())
		case errors.Is(err, service.ErrComposeUnpriced):
			WriteError(w, http.StatusBadRequest, CodeComposeUnpriced, err.Error())
		case errors.Is(err, service.ErrComposeBudget):
			WriteError(w, http.StatusBadRequest, CodeComposeBudget, err.Error())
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
