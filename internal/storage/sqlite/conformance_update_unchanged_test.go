package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_UpdateUnchanged runs the cross-driver conditional
// object write contract against a fresh SQLite database.
func TestConformance_UpdateUnchanged(t *testing.T) {
	storagetest.UpdateUnchangedConformance(t, newTestDriver(t))
}
