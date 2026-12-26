package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_BlobOwnership runs the cross-driver blob ownership
// contract against a fresh SQLite database.
func TestConformance_BlobOwnership(t *testing.T) {
	d := newTestDriver(t)
	storagetest.BlobOwnershipConformance(t, d, storagetest.ProjectionDB{DB: d.DB(), Dialect: indexsig.DialectSQLite})
}
