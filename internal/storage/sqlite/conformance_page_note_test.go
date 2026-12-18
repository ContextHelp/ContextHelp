package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_PageNote runs the cross-driver page note contract
// against a fresh SQLite database.
func TestConformance_PageNote(t *testing.T) {
	storagetest.PageNoteConformance(t, newTestDriver(t))
}
