//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ClaimIndex runs the cross-driver claim_index contract
// against a fresh Postgres database.
func TestConformance_ClaimIndex(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ClaimIndexConformance(t, drv)
}
