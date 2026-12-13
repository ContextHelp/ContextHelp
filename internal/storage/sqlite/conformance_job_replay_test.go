package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobReplay runs the cross-driver contract for the
// re-run of a failed job against a fresh SQLite database.
func TestConformance_JobReplay(t *testing.T) {
	storagetest.JobReplayConformance(t, newTestDriver(t))
}
