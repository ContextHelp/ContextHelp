package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ObjectSourceFilter runs the cross-driver ObjectFilter.Source
// contract against a fresh SQLite database.
func TestConformance_ObjectSourceFilter(t *testing.T) {
	storagetest.ObjectSourceFilterConformance(t, newTestDriver(t))
}
