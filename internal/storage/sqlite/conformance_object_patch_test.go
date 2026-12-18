package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ObjectPatch runs the cross-driver one-transaction
// object patch contract against a fresh SQLite database.
func TestConformance_ObjectPatch(t *testing.T) {
	storagetest.ObjectPatchConformance(t, newTestDriver(t))
}
