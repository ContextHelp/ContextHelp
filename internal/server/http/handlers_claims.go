package http

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// claimListParams are the query parameters of GET /claims.
var claimListParams = []string{"object", "entity", "lang", "kind", "limit"}

// ListClaims handles GET /api/v1/claims: the claims the caller may see,
// each with its quote, its offsets in the object's text, its language,
// kind and date, and the entities it is about. The filters narrow:
// object, entity, lang, kind; limit bounds the answer (default 50, most
// 500). A claim is visible only with its object.
func ListClaims(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if perr := checkParams(q, claimListParams); perr != nil {
			writeParamError(w, perr)
			return
		}
		limit, perr := intParam(q, "limit", service.DefaultClaimLimit, 1, service.MaxClaimLimit)
		if perr != nil {
			writeParamError(w, perr)
			return
		}
		if kind := q.Get("kind"); kind != "" && !slices.Contains(storage.ClaimKinds, kind) {
			writeParamError(w, badParam("kind", "kind must be one of %s", strings.Join(storage.ClaimKinds, ", ")))
			return
		}
		claims, err := svc.Claims(r.Context(), service.ClaimFilter{
			ObjectID: q.Get("object"), Entity: q.Get("entity"), Lang: q.Get("lang"),
			Kind: q.Get("kind"), Limit: limit,
		})
		if !writeClaimError(w, err) {
			return
		}
		if claims == nil {
			claims = []storage.ClaimView{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": claims})
	}
}

// GetClaim handles GET /api/v1/claims/{object}/{n}: claim n of an object.
// An unknown or hidden object or claim is a 404.
func GetClaim(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, ok := service.ParseClaimOrdinal(chi.URLParam(r, "n"))
		if !ok {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "claim number must be a non-negative integer")
			return
		}
		object, _ := url.PathUnescape(chi.URLParam(r, "object"))
		if object == "" || strings.Contains(object, "/") {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "claim object is not an object ID")
			return
		}
		c, err := svc.Claim(r.Context(), service.ClaimID(object, n))
		if !writeClaimError(w, err) {
			return
		}
		WriteJSON(w, http.StatusOK, c)
	}
}

// writeClaimError answers err when there is one and reports whether the
// handler may go on: a malformed query is a 400, an unknown or hidden
// object or claim a 404.
func writeClaimError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, service.ErrInvalidClaimQuery):
		WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, storage.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, "claim not found")
	default:
		WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
	}
	return false
}

// claimLinkParams are the query parameters of GET /claims/links.
var claimLinkParams = []string{"object", "claim", "type", "limit"}

// ListClaimLinks handles GET /api/v1/claims/links: the typed links
// between claims (duplicates, complements, supersedes, contradicts) of
// one object or one claim, each with its two claims, confidence, reason
// and provenance. A link is visible only when both claims' objects are.
// It reads; links are written by the claim-link job.
func ListClaimLinks(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if perr := checkParams(q, claimLinkParams); perr != nil {
			writeParamError(w, perr)
			return
		}
		limit, perr := intParam(q, "limit", service.DefaultClaimLinkLimit, 1, service.MaxClaimLinkLimit)
		if perr != nil {
			writeParamError(w, perr)
			return
		}
		if q.Get("object") == "" && q.Get("claim") == "" {
			writeParamError(w, badParam("object", "name an object or a claim"))
			return
		}
		links, err := svc.ClaimLinks(r.Context(), service.ClaimLinkFilter{
			ObjectID: q.Get("object"), ClaimID: q.Get("claim"), Type: q.Get("type"), Limit: limit,
		})
		if !writeClaimError(w, err) {
			return
		}
		if links == nil {
			links = []service.ClaimLinkView{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": links})
	}
}
