package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Anchor runs the highlight anchor contract against a
// fresh SQLite database.
func TestConformance_Anchor(t *testing.T) {
	storagetest.AnchorConformance(t, newTestDriver(t))
}
