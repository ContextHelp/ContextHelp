package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Stance runs the cross-driver stance contract against a
// fresh SQLite database.
func TestConformance_Stance(t *testing.T) {
	storagetest.StanceConformance(t, newTestDriver(t))
}
