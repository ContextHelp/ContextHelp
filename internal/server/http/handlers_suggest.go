package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// maxSuggestBody caps a suggest request body. The content read is
// capped lower (the service reads its first 256 KiB).
const maxSuggestBody = 1 << 20

// suggestBody is the POST /suggest/{tags,mentions} body. Nothing of it
// is stored or logged.
type suggestBody struct {
	Content string `json:"content"`
	URL     string `json:"url"`
	Title   string `json:"title"`
	Profile string `json:"profile"`
	Limit   int    `json:"limit"`
}

// SuggestQuery handles GET /api/v1/suggest/{tags,mentions}: existing
// tags starting with q, or visible entities containing it, for
// autocomplete. The model is never asked; beside the rows, "model" names
// the model a POST draft from this caller would be sent to, and
// "embedding" the embedder related and seen-before would use on it
// (each "none", "local" or "hosted"), for the client to disclose before
// sending one.
func SuggestQuery(svc *service.Service, kind string, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if err := checkParams(q, []string{"q", "profile", "limit"}); err != nil {
			writeParamError(w, err)
			return
		}
		if strings.TrimSpace(q.Get("q")) == "" {
			writeParamError(w, badParam("q", "q is required"))
			return
		}
		limit, perr := intParam(q, "limit", service.SuggestDefaultLimit, 1, service.SuggestMaxLimit)
		if perr != nil {
			writeParamError(w, perr)
			return
		}
		res, err := svc.Suggest(r.Context(), service.SuggestRequest{
			Kind: kind, Query: q.Get("q"), Profile: q.Get("profile"), Limit: limit,
			Visible: entityVisible(r, gate),
		})
		if err != nil {
			suggestQueryErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"data": rowsOrEmpty(res.Rows), "model": svc.SuggestDraftModel(r.Context()),
			"embedding": svc.SuggestDraftEmbedding(r.Context()),
		})
	}
}

// SuggestDraft handles POST /api/v1/suggest/{tags,mentions}: suggestions
// for a capture draft (content, title, url), and beside them the model
// the draft was sent to and the embedder related and seen-before would
// use on it (each "none", "local" or "hosted") for the client to
// disclose. The draft is read and dropped.
func SuggestDraft(svc *service.Service, kind string, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxSuggestBody)
		var body suggestBody
		if !decodeSuggestBody(w, r, &body) {
			return
		}
		res, err := svc.Suggest(r.Context(), service.SuggestRequest{
			Kind: kind, Content: body.Content, Title: body.Title, URL: body.URL,
			Profile: body.Profile, Limit: body.Limit, Visible: entityVisible(r, gate),
		})
		if err != nil {
			suggestDraftErrors.write(w, r, err)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"data": rowsOrEmpty(res.Rows), "model": res.Model,
			"embedding": svc.SuggestDraftEmbedding(r.Context()),
		})
	}
}

// decodeSuggestBody is decodeStrict answering 413 for a body over the
// cap.
func decodeSuggestBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: trailing data")
		return false
	}
	if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body over the suggest limit")
		return false
	}
	if err != nil {
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

// entityVisible is the inbound gate's namespace check for the caller, as
// GET /entities applies it (unmetered); nil when no gate applies.
func entityVisible(r *http.Request, gate *registry.InboundGate) func(string) bool {
	g := entityGate(r, gate)
	if g == nil {
		return nil
	}
	principal := gatePrincipal(r)
	return func(namespace string) bool {
		return g.Check(r.Context(), principal, namespace) == nil
	}
}

// rowsOrEmpty is rows, an empty array rather than null.
func rowsOrEmpty(rows []service.Suggestion) []service.Suggestion {
	if rows == nil {
		return []service.Suggestion{}
	}
	return rows
}

// suggestQueryErrors is GET /suggest/{tags,mentions}' error table: q and
// limit are checked before the call, so an invalid suggest names the
// profile (400 INVALID_PARAM), whatever its cause.
var suggestQueryErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidSuggest", is: []error{service.ErrInvalidSuggest}, write: func(w http.ResponseWriter, err error) {
		writeParamError(w, badParam("profile", "%s", err.Error()))
	}},
}}

// suggestDraftErrors is POST /suggest/{tags,mentions}' error table.
var suggestDraftErrors = errorTable{code: "INTERNAL_ERROR", rules: []errorRule{
	{name: "ErrInvalidSuggest", is: []error{service.ErrInvalidSuggest}, status: http.StatusBadRequest, code: "INVALID_REQUEST"},
}}
