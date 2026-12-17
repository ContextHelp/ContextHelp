package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Elements runs the element capture contract against a
// fresh SQLite database.
func TestConformance_Elements(t *testing.T) {
	storagetest.ElementsConformance(t, newTestDriver(t))
}
