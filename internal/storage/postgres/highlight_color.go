package postgres

import (
	"context"
	"database/sql"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// highlightColorArg is c as the objects.highlight_color column stores
// it: NULL for none.
func highlightColorArg(c *storage.HighlightColor) any {
	if c == nil {
		return nil
	}
	return string(*c)
}

// nullHighlightColor is a highlight_color column read back: nil for NULL.
func nullHighlightColor(v sql.NullString) *storage.HighlightColor {
	if !v.Valid {
		return nil
	}
	c := storage.HighlightColor(v.String)
	return &c
}

// SetHighlightColor implements storage.ObjectStore: Patch with the
// colour alone.
func (s *ObjectStore) SetHighlightColor(ctx context.Context, id string, u storage.HighlightColorUpdate) (bool, error) {
	res, err := s.Patch(ctx, id, storage.ObjectPatchWrite{HighlightColor: &u, IfVersion: u.IfVersion})
	if err != nil {
		return false, err
	}
	return res.HighlightColorChanged, nil
}
