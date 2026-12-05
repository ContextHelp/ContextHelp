package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestCollectionsCRUDAndItems(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	now := time.Now()
	require.NoError(t, ts.driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "obj_col1", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, ts.driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "obj_col2", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
	}))

	// Create selection collection.
	resp, body := doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections",
		`{"name":"Favorites","medium":"podcast","profile":"personal","settings":{"language":"en-US"}}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	var created storage.Collection
	require.NoError(t, json.Unmarshal(body, &created))
	assert.NotEmpty(t, created.ID)
	assert.Equal(t, storage.CollectionKindSelection, created.Kind)
	assert.Equal(t, "Favorites", created.Name)
	assert.Equal(t, storage.MediumPodcast, created.Medium)
	assert.Equal(t, "personal", created.ProfileID)
	assert.Equal(t, storage.CollectionSettings{Language: "en-US"}, created.Settings)

	// List collections filtered by profile and kind.
	resp, body = doJSONReq(t, http.MethodGet, ts.URL+"/api/v1/collections?profile=personal&kind=selection", "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var listed struct {
		Collections []*storage.Collection `json:"collections"`
		Total       int                   `json:"total"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	assert.Equal(t, 1, listed.Total)
	assert.Equal(t, created.ID, listed.Collections[0].ID)

	// Patch collection settings.
	resp, body = doJSONReq(t, http.MethodPatch, ts.URL+"/api/v1/collections/"+created.ID+"/settings",
		`{"pipeline":"text.short"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var updated storage.Collection
	require.NoError(t, json.Unmarshal(body, &updated))
	assert.Equal(t, storage.CollectionSettings{Pipeline: "text.short", Language: "en-US"}, updated.Settings)

	// Add item.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections/"+created.ID+"/items",
		`{"object_id":"obj_col1","item_key":"ep:01","home":true}`)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))
	var addOut struct {
		Item  storage.CollectionItem `json:"item"`
		Added bool                   `json:"added"`
	}
	require.NoError(t, json.Unmarshal(body, &addOut))
	assert.True(t, addOut.Added)
	assert.Equal(t, "ep:01", addOut.Item.ItemKey)

	// Idempotent re-add returns 200 added=false.
	resp, body = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections/"+created.ID+"/items",
		`{"object_id":"obj_col1","item_key":"ep:01"}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	require.NoError(t, json.Unmarshal(body, &addOut))
	assert.False(t, addOut.Added)

	// Different object under taken item_key returns 409 CONFLICT.
	resp, _ = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections/"+created.ID+"/items",
		`{"object_id":"obj_col2","item_key":"ep:01"}`)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)

	// Missing object returns 404 NOT_FOUND.
	resp, _ = doJSONReq(t, http.MethodPost, ts.URL+"/api/v1/collections/"+created.ID+"/items",
		`{"object_id":"obj_missing","item_key":"ep:99"}`)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Get collection returns detail + items.
	resp, body = doJSONReq(t, http.MethodGet, ts.URL+"/api/v1/collections/"+created.ID, "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var detail collectionDetail
	require.NoError(t, json.Unmarshal(body, &detail))
	assert.Equal(t, created.ID, detail.ID)
	require.Len(t, detail.Items, 1)
	assert.Equal(t, "obj_col1", detail.Items[0].ObjectID)

	// List items endpoint.
	resp, body = doJSONReq(t, http.MethodGet, ts.URL+"/api/v1/collections/"+created.ID+"/items", "")
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var itemsOut struct {
		Items []*storage.CollectionItem `json:"items"`
		Total int                       `json:"total"`
	}
	require.NoError(t, json.Unmarshal(body, &itemsOut))
	assert.Equal(t, 1, itemsOut.Total)

	// Remove item by escaped key.
	resp, _ = doJSONReq(t, http.MethodDelete, ts.URL+"/api/v1/collections/"+created.ID+"/items/"+url.PathEscape("ep:01"), "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	// Removing again returns 404.
	resp, _ = doJSONReq(t, http.MethodDelete, ts.URL+"/api/v1/collections/"+created.ID+"/items/"+url.PathEscape("ep:01"), "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	// Delete collection.
	resp, _ = doJSONReq(t, http.MethodDelete, ts.URL+"/api/v1/collections/"+created.ID, "")
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	resp, _ = doJSONReq(t, http.MethodGet, ts.URL+"/api/v1/collections/"+created.ID, "")
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestCollectionsRoutesClosedToRestrictedViewer(t *testing.T) {
	e := newCapabilityEnv(t)
	for _, path := range []string{"/api/v1/collections", "/api/v1/collections/col_1", "/api/v1/collections/col_1/items"} {
		code, body := e.do(t, http.MethodGet, path, capColleagueToken)
		assert.Equal(t, http.StatusForbidden, code, "GET %s: %s", path, body)
		assert.Contains(t, string(body), CodeNotShared, "GET %s", path)
	}
}
