//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_HighlightColor runs the cross-driver highlight colour
// contract (the column, the version the change trigger bumps, the
// restricted viewer's refusal) against a fresh Postgres database.
func TestConformance_HighlightColor(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.HighlightColorConformance(t, drv)
}
