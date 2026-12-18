//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ObjectPatch runs the cross-driver one-transaction
// object patch contract (every part in one transaction, the hold and
// the version read in it) against a fresh Postgres database.
func TestConformance_ObjectPatch(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ObjectPatchConformance(t, drv)
}
