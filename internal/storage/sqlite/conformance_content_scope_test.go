package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ObjectContentScope runs the cross-driver content scope
// filter contract (IDs, SessionID, SourceMatch) against a fresh SQLite
// database.
func TestConformance_ObjectContentScope(t *testing.T) {
	storagetest.ObjectContentScopeConformance(t, newTestDriver(t))
}
