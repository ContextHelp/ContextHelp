package dpkmsclient

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const collectionsPath = "/api/v1/collections"

func collectionPath(id string) string {
	return collectionsPath + "/" + url.PathEscape(id)
}

// CollectionCreate is the body of POST /api/v1/collections.
type CollectionCreate struct {
	Name     string                      `json:"name"`
	Kind     string                      `json:"kind,omitempty"`
	Medium   string                      `json:"medium,omitempty"`
	Profile  string                      `json:"profile,omitempty"`
	FeedID   string                      `json:"feed_id,omitempty"`
	Settings *storage.CollectionSettings `json:"settings,omitempty"`
}

// CollectionQuery filters GET /api/v1/collections.
type CollectionQuery struct {
	Profile string
	Kind    string
	Limit   int
	Offset  int
}

// CollectionDetail is the response of GET /api/v1/collections/{id}.
type CollectionDetail struct {
	*storage.Collection
	Items []*storage.CollectionItem `json:"items"`
}

// CollectionItemAdd is the body of POST /api/v1/collections/{id}/items.
type CollectionItemAdd struct {
	ObjectID string `json:"object_id"`
	ItemKey  string `json:"item_key,omitempty"`
	Home     bool   `json:"home,omitempty"`
	Position int    `json:"position,omitempty"`
}

// CollectionItemAddResult is the response of POST /api/v1/collections/{id}/items.
type CollectionItemAddResult struct {
	Item  *storage.CollectionItem `json:"item"`
	Added bool                    `json:"added"`
}

// CreateCollection creates a collection (POST /api/v1/collections).
func (c *Client) CreateCollection(ctx context.Context, req CollectionCreate) (*storage.Collection, error) {
	var out storage.Collection
	if err := c.Post(ctx, collectionsPath, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListCollections lists collections matching q (GET /api/v1/collections).
func (c *Client) ListCollections(ctx context.Context, q CollectionQuery) ([]*storage.Collection, error) {
	v := url.Values{}
	if q.Profile != "" {
		v.Set("profile", q.Profile)
	}
	if q.Kind != "" {
		v.Set("kind", q.Kind)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Offset > 0 {
		v.Set("offset", strconv.Itoa(q.Offset))
	}
	var out struct {
		Collections []*storage.Collection `json:"collections"`
	}
	if err := c.Get(ctx, collectionsPath, v, &out); err != nil {
		return nil, err
	}
	return out.Collections, nil
}

// GetCollection returns one collection and its items (GET /api/v1/collections/{id}).
func (c *Client) GetCollection(ctx context.Context, id string) (*CollectionDetail, error) {
	var out CollectionDetail
	if err := c.Get(ctx, collectionPath(id), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateCollectionSettings patches pipeline and/or language settings on a
// collection (PATCH /api/v1/collections/{id}/settings).
func (c *Client) UpdateCollectionSettings(ctx context.Context, id string, body map[string]any) (*storage.Collection, error) {
	var out storage.Collection
	req := Request{Method: http.MethodPatch, Path: collectionPath(id) + "/settings", Body: body}
	if err := c.Do(ctx, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteCollection removes a collection (DELETE /api/v1/collections/{id}).
func (c *Client) DeleteCollection(ctx context.Context, id string) error {
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: collectionPath(id)}, nil)
}

// ListCollectionItems lists items of a collection (GET /api/v1/collections/{id}/items).
func (c *Client) ListCollectionItems(ctx context.Context, id string, limit, offset int) ([]*storage.CollectionItem, error) {
	v := url.Values{}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		v.Set("offset", strconv.Itoa(offset))
	}
	var out struct {
		Items []*storage.CollectionItem `json:"items"`
	}
	if err := c.Get(ctx, collectionPath(id)+"/items", v, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// AddCollectionItem adds an object to a collection (POST /api/v1/collections/{id}/items).
func (c *Client) AddCollectionItem(ctx context.Context, id string, item CollectionItemAdd) (*CollectionItemAddResult, error) {
	var out CollectionItemAddResult
	if err := c.Post(ctx, collectionPath(id)+"/items", item, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveCollectionItem removes an item by key from a collection
// (DELETE /api/v1/collections/{id}/items/{key}).
func (c *Client) RemoveCollectionItem(ctx context.Context, id, itemKey string) error {
	path := collectionPath(id) + "/items/" + url.PathEscape(itemKey)
	return c.Do(ctx, Request{Method: http.MethodDelete, Path: path}, nil)
}
