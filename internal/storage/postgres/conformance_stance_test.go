//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Stance runs the cross-driver stance contract (stance,
// history, the version the change trigger bumps, counts and sort, the
// restricted viewer's refusals) against a fresh Postgres database.
func TestConformance_Stance(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.StanceConformance(t, drv)
}
