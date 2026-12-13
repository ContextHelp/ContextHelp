//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Stance runs the cross-driver stance contract against a
// fresh Postgres database.
func TestConformance_Stance(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.StanceConformance(t, drv)
}
