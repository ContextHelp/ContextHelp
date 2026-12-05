//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Collections runs the cross-driver collection store
// contract against a fresh Postgres database.
func TestConformance_Collections(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.CollectionConformance(t, drv)
}
