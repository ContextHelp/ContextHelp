//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ClaimLinks runs the cross-driver claim-link storage
// contract against a fresh Postgres database.
func TestConformance_ClaimLinks(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ClaimLinkConformance(t, drv)
}
