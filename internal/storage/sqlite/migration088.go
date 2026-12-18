package sqlite

import (
	"context"
	"fmt"
)

// highlightColorCheck bounds objects.highlight_color to the highlight
// colors (storage.HighlightColors).
const highlightColorCheck = `CHECK (highlight_color IS NULL OR highlight_color IN ('yellow', 'cyan', 'pink'))`

// migrate088HighlightColor adds objects.highlight_color (nullable, the
// highlight colors only): the color a highlight is painted in. Not an
// FTS input, so no re-projection follows. Idempotent.
func migrate088HighlightColor(ctx context.Context, d *Driver) error {
	if err := addTableColumnIfMissing(ctx, d, "objects", "highlight_color", "TEXT "+highlightColorCheck); err != nil {
		return fmt.Errorf("add objects.highlight_color: %w", err)
	}
	return nil
}
