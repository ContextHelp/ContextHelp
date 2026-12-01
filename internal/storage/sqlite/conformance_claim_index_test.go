package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ClaimIndex runs the cross-driver claim_index contract
// against a fresh SQLite database.
func TestConformance_ClaimIndex(t *testing.T) {
	storagetest.ClaimIndexConformance(t, newTestDriver(t))
}
