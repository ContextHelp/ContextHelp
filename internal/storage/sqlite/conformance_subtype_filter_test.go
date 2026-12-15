package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_SubtypeFilter runs the subtype filter and keyset contract
// against a fresh SQLite database.
func TestConformance_SubtypeFilter(t *testing.T) {
	storagetest.SubtypeFilterConformance(t, newTestDriver(t))
}
