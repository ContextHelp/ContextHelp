//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_UpdateUnchanged runs the cross-driver conditional
// object write contract against a fresh Postgres database.
func TestConformance_UpdateUnchanged(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.UpdateUnchangedConformance(t, drv)
}
