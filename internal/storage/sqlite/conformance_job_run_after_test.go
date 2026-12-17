package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobRunAfter runs the cross-driver job wait contract
// against a fresh SQLite database.
func TestConformance_JobRunAfter(t *testing.T) {
	storagetest.JobRunAfterConformance(t, newTestDriver(t))
}
