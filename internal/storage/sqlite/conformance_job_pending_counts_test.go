package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobPendingCounts runs the cross-driver job pending-count contract
// against a fresh SQLite database.
func TestConformance_JobPendingCounts(t *testing.T) {
	storagetest.JobPendingCountsConformance(t, newTestDriver(t))
}
