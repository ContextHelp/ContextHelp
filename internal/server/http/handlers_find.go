package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// maxFindBody caps a find request body.
const maxFindBody = 1 << 20

// Find handles POST /api/v1/find: full-text, vector or hybrid search with
// diagnostics, and optionally a score breakdown and facet counts. sem
// embeds the query with the provider configured where dpkms runs.
//
// A malformed body is 400 INVALID_REQUEST. A semantic leg that cannot run
// while the request turns fallback_to_fts off is 422
// SEMANTIC_UNAVAILABLE, naming the status and model in details. With the
// fallback on (the default) the search answers full-text only and says
// why in diagnostics.semantic.
//
// The search is recorded in the caller's search history unless the body
// sets "history": false, which the response confirms with
// X-Search-History: off; a history that is not a boolean is 400.
func Find(svc *service.Service, sem retrieval.SemanticSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			service.FindRequest
			History json.RawMessage `json:"history"`
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFindBody))
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		req := body.FindRequest
		// a person's search is recorded unless it opts out; the MCP tool
		// never sets it
		req.RecordHistory = true
		if body.History != nil {
			if string(body.History) == "null" || json.Unmarshal(body.History, &req.RecordHistory) != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "history must be true or false")
				return
			}
		}
		// A present but empty filter.tagged is an error, as on GET /objects
		// and in MCP; the decoded string cannot tell it from an absent key.
		var probe struct {
			Filter struct {
				Tagged *string `json:"tagged"`
			} `json:"filter"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.Filter.Tagged != nil && strings.TrimSpace(*probe.Filter.Tagged) == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "filter.tagged is empty: omit it to select every tag")
			return
		}

		res, err := svc.Find(r.Context(), req, sem)
		if err != nil {
			findErrors.write(w, r, err)
			return
		}
		if !req.RecordHistory {
			w.Header().Set(HeaderSearchHistory, "off")
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// findErrors is POST /find's error table: a semantic search the
// instance cannot serve is a 422 naming the embedding state.
var findErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidFind", is: []error{service.ErrInvalidFind}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
	{name: "SemanticUnavailableError", as: func(err error) bool {
		var unavailable *service.SemanticUnavailableError
		return errors.As(err, &unavailable)
	}, write: func(w http.ResponseWriter, err error) {
		var unavailable *service.SemanticUnavailableError
		errors.As(err, &unavailable)
		details := map[string]any{"status": unavailable.Report.Status}
		if unavailable.Report.ModelID != "" {
			details["model_id"] = unavailable.Report.ModelID
		}
		WriteJSON(w, http.StatusUnprocessableEntity, ErrorEnvelope{Error: ErrorBody{
			Code:    "SEMANTIC_UNAVAILABLE",
			Message: unavailable.Error(),
			Details: details,
		}})
	}},
}}
