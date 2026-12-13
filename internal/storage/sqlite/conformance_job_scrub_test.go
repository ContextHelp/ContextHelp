package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobScrub runs the job scrub contract against a fresh
// SQLite database.
func TestConformance_JobScrub(t *testing.T) {
	storagetest.JobScrubConformance(t, newTestDriver(t))
}
