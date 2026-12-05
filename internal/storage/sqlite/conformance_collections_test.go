package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Collections runs the cross-driver collection store
// contract against a fresh SQLite database.
func TestConformance_Collections(t *testing.T) {
	storagetest.CollectionConformance(t, newTestDriver(t))
}
