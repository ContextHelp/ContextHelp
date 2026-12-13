package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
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

// feedbackBody is the POST /suggest/feedback body.
type feedbackBody struct {
	Value    string `json:"value"`
	Kind     string `json:"kind"`
	Accepted *bool  `json:"accepted"`
}

// SuggestQuery handles GET /api/v1/suggest/{tags,mentions}: existing
// tags starting with q, or visible entities containing it, for
// autocomplete. The model is never asked.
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
		rows, err := svc.Suggest(r.Context(), service.SuggestRequest{
			Kind: kind, Query: q.Get("q"), Profile: q.Get("profile"), Limit: limit,
			Visible: entityVisible(r, gate),
		})
		if errors.Is(err, service.ErrInvalidSuggest) {
			// q and limit are checked above: what is left is the profile.
			writeParamError(w, badParam("profile", "%s", err.Error()))
			return
		}
		writeSuggestions(w, rows, err)
	}
}

// SuggestDraft handles POST /api/v1/suggest/{tags,mentions}: suggestions
// for a capture draft (content, title, url). The draft is read and
// dropped.
func SuggestDraft(svc *service.Service, kind string, gate *registry.InboundGate) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxSuggestBody)
		var body suggestBody
		if !decodeSuggestBody(w, r, &body) {
			return
		}
		rows, err := svc.Suggest(r.Context(), service.SuggestRequest{
			Kind: kind, Content: body.Content, Title: body.Title, URL: body.URL,
			Profile: body.Profile, Limit: body.Limit, Visible: entityVisible(r, gate),
		})
		if errors.Is(err, service.ErrInvalidSuggest) {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
			return
		}
		writeSuggestions(w, rows, err)
	}
}

// SuggestFeedback handles POST /api/v1/suggest/feedback: the caller
// accepted or dismissed one suggestion. 204 on success.
func SuggestFeedback(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxSuggestBody)
		var body feedbackBody
		if !decodeSuggestBody(w, r, &body) {
			return
		}
		if body.Accepted == nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "accepted is required")
			return
		}
		err := svc.RecordSuggestFeedback(r.Context(), body.Kind, body.Value, *body.Accepted)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, service.ErrInvalidSuggest):
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
		case errors.Is(err, storage.ErrNotImplemented):
			WriteError(w, http.StatusNotImplemented, "NOT_IMPLEMENTED", "this storage backend keeps no suggestion feedback")
		default:
			// A principal-less viewer's refusal answers 403 NOT_SHARED
			// (WriteError); a missing viewer stays a 500.
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		}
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

func writeSuggestions(w http.ResponseWriter, rows []service.Suggestion, err error) {
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
		return
	}
	if rows == nil {
		rows = []service.Suggestion{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"data": rows})
}
