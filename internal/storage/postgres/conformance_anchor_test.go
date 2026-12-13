//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Anchor runs the highlight anchor contract against a
// fresh Postgres database.
func TestConformance_Anchor(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.AnchorConformance(t, drv)
}
