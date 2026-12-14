package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// maxRelatedBody caps a related request body: the extension's page
// markdown cap (512 KiB) plus the rest of the draft.
const maxRelatedBody = 576 << 10

// RelatedDraft handles POST /api/v1/related (service.RelatedDraft on a
// service.RelatedDraftWire; unknown fields refused): objects related to
// a capture draft (same source, shared mentions, similar content through
// sem when the service allows an embedder for the caller's draft) and
// whether the caller has captured the URL before. The answer is the
// service.RelatedResult as it marshals: every row one the caller's
// viewer sees, the owner's rows with their stance, nobody else's with
// the key. A query string is refused: draft content travels only in the
// body. The draft is read and dropped, never stored or logged.
func RelatedDraft(svc *service.Service, sem retrieval.SemanticSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := checkParams(r.URL.Query()); err != nil {
			writeParamError(w, err)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRelatedBody)
		var body service.RelatedDraftWire
		if !decodeRelatedBody(w, r, &body) {
			return
		}
		res, err := svc.RelatedDraft(r.Context(), body, sem)
		if err != nil {
			relatedDraftErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// decodeRelatedBody is decodeStrict answering 413 for a body over the
// cap. Its messages name a field or a JSON position, never a value.
func decodeRelatedBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the related limit")
		return false
	}
	if err != nil {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
		return false
	}
	if dec.More() {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: trailing data")
		return false
	}
	return true
}

// relatedDraftErrors is POST /related's error table.
var relatedDraftErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidRelated", is: []error{service.ErrInvalidRelated}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
}}
