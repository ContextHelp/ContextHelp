package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobResubmit runs the cross-driver job resubmit contract
// against a fresh SQLite database.
func TestConformance_JobResubmit(t *testing.T) {
	storagetest.JobResubmitConformance(t, newTestDriver(t))
}
