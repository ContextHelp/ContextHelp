package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobDedupKey runs the cross-driver job content-dedup contract
// against a fresh SQLite database.
func TestConformance_JobDedupKey(t *testing.T) {
	storagetest.JobDedupKeyConformance(t, newTestDriver(t))
}
