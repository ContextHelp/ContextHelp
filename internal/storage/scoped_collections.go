package storage

import "context"

// restrictedCollections fails closed for restricted viewers: collections and
// their items are owner-only (ADR-080 §6); no share policy covers them.
type restrictedCollections struct{ inner CollectionStore }

var _ CollectionStore = restrictedCollections{}

func (v restrictedCollections) Create(_ context.Context, _ *Collection) error {
	return restrictedWrite("Collections", "Create")
}

func (v restrictedCollections) CreateFeedCollection(_ context.Context, _ *Collection) error {
	return restrictedWrite("Collections", "CreateFeedCollection")
}

func (v restrictedCollections) Get(_ context.Context, _ string) (*Collection, error) {
	return nil, restrictedRead("Collections", "Get")
}

func (v restrictedCollections) GetByFeed(_ context.Context, _ string) (*Collection, error) {
	return nil, restrictedRead("Collections", "GetByFeed")
}

func (v restrictedCollections) List(_ context.Context, _ CollectionFilter) ([]*Collection, error) {
	return nil, restrictedRead("Collections", "List")
}

func (v restrictedCollections) UpdateSettings(_ context.Context, _ string, _ CollectionSettings) error {
	return restrictedWrite("Collections", "UpdateSettings")
}

func (v restrictedCollections) PatchSettings(_ context.Context, _ string, _ CollectionSettingsPatch) (CollectionSettings, error) {
	return CollectionSettings{}, restrictedWrite("Collections", "PatchSettings")
}

func (v restrictedCollections) Delete(_ context.Context, _ string) error {
	return restrictedWrite("Collections", "Delete")
}

func (v restrictedCollections) AddItem(_ context.Context, _ *CollectionItem) (bool, error) {
	return false, restrictedWrite("Collections", "AddItem")
}

func (v restrictedCollections) RemoveItem(_ context.Context, _, _ string) (string, error) {
	return "", restrictedWrite("Collections", "RemoveItem")
}

func (v restrictedCollections) ListItems(_ context.Context, _ string, _, _ int) ([]*CollectionItem, error) {
	return nil, restrictedRead("Collections", "ListItems")
}
