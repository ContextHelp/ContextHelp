package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// maxRelatedBody caps a related request body: the extension's page
// markdown cap (512 KiB) plus the rest of the draft.
const maxRelatedBody = 576 << 10

// relatedBody is the POST /related body: a capture draft. It is read
// and dropped, never stored or logged; draft fields are never read from
// the query string.
type relatedBody struct {
	URL      string   `json:"url"`
	Title    string   `json:"title"`
	Content  string   `json:"content"`
	Mentions []string `json:"mentions"`
	Profile  string   `json:"profile"`
	Limit    int      `json:"limit"`
	// NoHostedEmbedding: run no hosted embedder on this draft's text.
	NoHostedEmbedding bool `json:"no_hosted_embedding"`
}

// relatedRow is one row of the POST /related answer as a caller other
// than the owner gets it: no stance key.
type relatedRow struct {
	ObjectID  string    `json:"object_id"`
	Title     string    `json:"title"`
	Type      string    `json:"type"`
	CreatedAt time.Time `json:"created_at"`
	Reason    string    `json:"reason"`
}

// ownerRelatedRow is a row as the owner gets it: their own stance
// always present, null when none.
type ownerRelatedRow struct {
	relatedRow
	Stance *storage.Stance `json:"stance"`
}

// relatedAnswer is the POST /related answer. SeenBefore encodes as
// null when the caller sees no capture of the URL. Embedding names the
// embedder the draft's text was sent to for this request (none, local
// or hosted).
type relatedAnswer struct {
	Data       []any               `json:"data"`
	SeenBefore *service.SeenBefore `json:"seen_before"`
	Embedding  string              `json:"embedding"`
}

// RelatedDraft handles POST /api/v1/related: objects related to a
// capture draft (same source, shared mentions, similar content through
// sem when the service allows an embedder for the caller's draft) and whether the caller has
// captured the URL before. Every row is one the caller's viewer sees;
// the owner's rows carry their stance, nobody else's carry the key.
// A query string is refused: draft content travels only in the body.
func RelatedDraft(svc *service.Service, sem retrieval.SemanticSource) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := checkParams(r.URL.Query()); err != nil {
			writeParamError(w, err)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRelatedBody)
		var body relatedBody
		if !decodeRelatedBody(w, r, &body) {
			return
		}
		res, err := svc.RelatedToDraft(r.Context(), service.RelatedRequest{
			URL: body.URL, Title: body.Title, Content: body.Content,
			Mentions: body.Mentions, Profile: body.Profile, Limit: body.Limit,
			NoHostedEmbedding: body.NoHostedEmbedding,
		}, sem)
		if err != nil {
			relatedDraftErrors.write(w, r, err)
			return
		}
		out := relatedAnswer{Data: make([]any, len(res.Hits)), SeenBefore: res.SeenBefore, Embedding: res.Embedding}
		for i, h := range res.Hits {
			row := relatedRow{
				ObjectID: h.Object.ID, Title: objectTitle(h.Object), Type: h.Object.Type,
				CreatedAt: h.Object.CreatedAt, Reason: h.Reason,
			}
			if res.Owner {
				out.Data[i] = ownerRelatedRow{relatedRow: row, Stance: h.Stance}
				continue
			}
			out.Data[i] = row
		}
		WriteJSON(w, http.StatusOK, out)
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
