package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobFilterSourcePrefix runs the job source-prefix filter
// contract against a fresh SQLite database.
func TestConformance_JobFilterSourcePrefix(t *testing.T) {
	storagetest.JobSourcePrefixConformance(t, newTestDriver(t))
}
