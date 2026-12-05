package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type collectionDetail struct {
	*storage.Collection
	Items []*storage.CollectionItem `json:"items"`
}

// CreateCollection handles POST /api/v1/collections.
func CreateCollection(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name     string          `json:"name"`
			Kind     string          `json:"kind"`
			Medium   string          `json:"medium"`
			Profile  string          `json:"profile"`
			FeedID   string          `json:"feed_id"`
			Settings json.RawMessage `json:"settings"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		kind := strings.TrimSpace(req.Kind)
		if kind == "" {
			kind = storage.CollectionKindSelection
		}
		var settings storage.CollectionSettings
		if len(req.Settings) > 0 && string(req.Settings) != "null" {
			parsed, err := storage.ParseCollectionSettings(req.Settings)
			if err != nil {
				WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
				return
			}
			settings = parsed
		}

		col, err := svc.CreateCollection(r.Context(), service.CollectionSpec{
			Kind:      kind,
			Name:      strings.TrimSpace(req.Name),
			Medium:    strings.TrimSpace(req.Medium),
			ProfileID: strings.TrimSpace(req.Profile),
			FeedID:    strings.TrimSpace(req.FeedID),
			Settings:  settings,
		})
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusCreated, col)
	}
}

// ListCollections handles GET /api/v1/collections.
func ListCollections(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		cols, err := svc.ListCollections(r.Context(), storage.CollectionFilter{
			ProfileID: q.Get("profile"),
			Kind:      q.Get("kind"),
			Limit:     limit,
			Offset:    offset,
		})
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if cols == nil {
			cols = []*storage.Collection{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"collections": cols,
			"total":       len(cols),
		})
	}
}

// GetCollection handles GET /api/v1/collections/{id}.
func GetCollection(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		col, err := svc.GetCollection(r.Context(), id)
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		items, err := svc.ListCollectionItems(r.Context(), id, 0, 0)
		if err != nil {
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if items == nil {
			items = []*storage.CollectionItem{}
		}
		WriteJSON(w, http.StatusOK, collectionDetail{Collection: col, Items: items})
	}
}

// UpdateCollectionSettings handles PATCH /api/v1/collections/{id}/settings.
func UpdateCollectionSettings(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Pipeline *string `json:"pipeline"`
			Language *string `json:"language"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		patch := service.CollectionSettingsPatch{
			Pipeline: req.Pipeline,
			Language: req.Language,
		}
		if patch.Empty() {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "no settings to change")
			return
		}
		col, err := svc.UpdateCollectionSettings(r.Context(), chi.URLParam(r, "id"), patch)
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, col)
	}
}

// DeleteCollection handles DELETE /api/v1/collections/{id}.
func DeleteCollection(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := svc.DeleteCollection(r.Context(), chi.URLParam(r, "id")); err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ListCollectionItems handles GET /api/v1/collections/{id}/items.
func ListCollectionItems(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		offset, _ := strconv.Atoi(q.Get("offset"))
		items, err := svc.ListCollectionItems(r.Context(), chi.URLParam(r, "id"), limit, offset)
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		if items == nil {
			items = []*storage.CollectionItem{}
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"items": items,
			"total": len(items),
		})
	}
}

// AddCollectionItem handles POST /api/v1/collections/{id}/items.
func AddCollectionItem(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ObjectID string `json:"object_id"`
			ItemKey  string `json:"item_key"`
			Home     bool   `json:"home"`
			Position int    `json:"position"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON body: "+err.Error())
			return
		}
		objID := strings.TrimSpace(req.ObjectID)
		if objID == "" {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "object_id is required")
			return
		}
		itemKey := strings.TrimSpace(req.ItemKey)
		if itemKey == "" {
			itemKey = objID
		}
		it := &storage.CollectionItem{
			CollectionID: chi.URLParam(r, "id"),
			ObjectID:     objID,
			ItemKey:      itemKey,
			Home:         req.Home,
			Position:     req.Position,
		}
		added, err := svc.AddCollectionItem(r.Context(), it)
		if err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		status := http.StatusOK
		if added {
			status = http.StatusCreated
		}
		WriteJSON(w, status, map[string]any{
			"item":  it,
			"added": added,
		})
	}
}

// RemoveCollectionItem handles DELETE /api/v1/collections/{id}/items/{key}.
func RemoveCollectionItem(svc *service.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rawKey := chi.URLParam(r, "key")
		itemKey, err := url.PathUnescape(rawKey)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid item key")
			return
		}
		if err := svc.RemoveCollectionItem(r.Context(), chi.URLParam(r, "id"), itemKey); err != nil {
			if status, code, ok := feedRefusal(err); ok {
				WriteError(w, status, code, err.Error())
				return
			}
			WriteError(w, http.StatusInternalServerError, "INTERNAL_ERROR", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
