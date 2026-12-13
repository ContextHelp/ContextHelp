package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobCaptureLink runs the job capture link contract
// against a fresh SQLite database.
func TestConformance_JobCaptureLink(t *testing.T) {
	storagetest.JobCaptureLinkConformance(t, newTestDriver(t))
}
