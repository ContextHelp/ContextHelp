package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_HighlightColor runs the cross-driver highlight colour
// contract against a fresh SQLite database.
func TestConformance_HighlightColor(t *testing.T) {
	storagetest.HighlightColorConformance(t, newTestDriver(t))
}
