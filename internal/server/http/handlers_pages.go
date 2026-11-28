package http

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// defaultPageLimit is the page size of GET /pages without ?limit=.
const defaultPageLimit = 50

// ListPages handles GET /api/v1/pages: up to ?limit= entity pages
// (objects of type entity_page), newest first.
func ListPages(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if err := checkParams(q, []string{"limit"}); err != nil {
			writeParamError(w, err)
			return
		}
		limit, perr := intParam(q, "limit", defaultPageLimit, 1, 0)
		if perr != nil {
			writeParamError(w, perr)
			return
		}
		pages, err := svc.ListEntityPages(r.Context(), limit)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if pages == nil {
			pages = []*storage.KnowledgeObject{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{"data": pages})
	}
}

// pageSlug is the {slug} of the request, percent-decoded: the router hands
// over the raw path segment, and a ctxt://entity slug arrives escaped.
func pageSlug(w http.ResponseWriter, r *http.Request) (string, bool) {
	slug := chi.URLParam(r, "slug")
	if r.URL.RawPath == "" {
		return slug, true
	}
	slug, err := url.PathUnescape(slug)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidParam, "slug is not valid percent-encoding")
		return "", false
	}
	return slug, true
}

// GetPage handles GET /api/v1/pages/{slug}: the entity page of one
// entity slug.
func GetPage(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug, ok := pageSlug(w, r)
		if !ok {
			return
		}
		page, err := svc.GetEntityPage(r.Context(), slug)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if page == nil {
			WriteError(w, http.StatusNotFound, CodeNotFound, "entity page not found")
			return
		}
		WriteJSON(w, http.StatusOK, page)
	}
}

// RefreshPage handles POST /api/v1/pages/{slug}/refresh: recompile the
// page from its current sources, store it and return it.
func RefreshPage(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		slug, ok := pageSlug(w, r)
		if !ok {
			return
		}
		page, err := svc.RefreshEntityPage(r.Context(), slug)
		if errors.Is(err, storage.ErrNotFound) {
			WriteError(w, http.StatusNotFound, CodeNotFound, "entity page not found")
			return
		}
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, page)
	}
}
