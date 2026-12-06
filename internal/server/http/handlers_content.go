package http

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// maxContentBody caps a content request body: scope, instruction and the
// options, never source text.
const maxContentBody = 1 << 20

// Error codes of POST /api/v1/content.
const (
	// CodeContentProviderUnavailable is a 503: no model can answer a mode
	// that must not invent text. The ctxt client reports it as a
	// prerequisite failure (exit 70).
	CodeContentProviderUnavailable = "CONTENT_PROVIDER_UNAVAILABLE"
	// CodeContentUncited is a 422: the model's text cited no object in
	// scope, so it was refused.
	CodeContentUncited = "CONTENT_UNCITED"
	// CodeContentBadReply is a 502: the model did not answer in the shape
	// the request asked for.
	CodeContentBadReply = "CONTENT_BAD_REPLY"
	// CodeContentFailed is a 502: the model call failed.
	CodeContentFailed = "CONTENT_GENERATION_FAILED"
	// CodeContentUnfilled is a 422: a strict template run left a required
	// slot unfilled.
	CodeContentUnfilled = "CONTENT_UNFILLED"
	// CodeContentNoObjects is a 404: the scope selected no object.
	CodeContentNoObjects = "CONTENT_NO_OBJECTS"
)

// Content handles POST /api/v1/content: generate text from a scope of
// the owner's knowledge (ADR-090). The route holds content:generate;
// options.save also needs content:save.
func Content(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req content.Request
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxContentBody))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		if req.Options.Save {
			// A private instance attaches no principal: every caller is the owner.
			if p, ok := authn.FromContext(r.Context()); ok && !p.HasScope(authn.ScopeContentSave) {
				writeInsufficientScope(w, authn.ScopeContentSave, p.IsSession())
				return
			}
		}
		res, err := svc.Content(r.Context(), req)
		if err != nil {
			writeContentError(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
	}
}

// writeContentError maps a generation error to its status and code.
func writeContentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, content.ErrInvalid):
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", trimInvalid(err))
	case errors.Is(err, content.ErrNoObjects):
		WriteError(w, http.StatusNotFound, CodeContentNoObjects, err.Error())
	case errors.Is(err, service.ErrContentOwnerOnly):
		WriteError(w, http.StatusForbidden, "NOT_SHARED", err.Error())
	case errors.Is(err, content.ErrProviderUnavailable):
		WriteError(w, http.StatusServiceUnavailable, CodeContentProviderUnavailable, trimInvalid(err))
	case errors.Is(err, content.ErrUnfilled):
		WriteError(w, http.StatusUnprocessableEntity, CodeContentUnfilled, err.Error())
	case errors.Is(err, content.ErrUncited):
		WriteError(w, http.StatusUnprocessableEntity, CodeContentUncited, err.Error())
	case errors.Is(err, content.ErrBadReply):
		WriteError(w, http.StatusBadGateway, CodeContentBadReply, err.Error())
	default:
		WriteError(w, http.StatusBadGateway, CodeContentFailed, err.Error())
	}
}

// trimInvalid is err's message without the sentinel prefix.
func trimInvalid(err error) string {
	msg := err.Error()
	for _, p := range []string{content.ErrInvalid.Error() + ": ", content.ErrProviderUnavailable.Error() + ": "} {
		msg = strings.TrimPrefix(msg, p)
	}
	return msg
}
