//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_BlobOwnership runs the cross-driver blob ownership
// contract against a fresh Postgres database.
func TestConformance_BlobOwnership(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.BlobOwnershipConformance(t, drv, storagetest.ProjectionDB{DB: drv.DB(), Dialect: indexsig.DialectPostgres})
}
