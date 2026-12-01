package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobPrincipal runs the job principal contract against a
// fresh SQLite database.
func TestConformance_JobPrincipal(t *testing.T) {
	storagetest.JobPrincipalConformance(t, newTestDriver(t))
}
