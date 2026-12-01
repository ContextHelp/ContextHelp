package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ClaimLinks runs the cross-driver claim-link storage
// contract against a fresh SQLite database.
func TestConformance_ClaimLinks(t *testing.T) {
	storagetest.ClaimLinkConformance(t, newTestDriver(t))
}
