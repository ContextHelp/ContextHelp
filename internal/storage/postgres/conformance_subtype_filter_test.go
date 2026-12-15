//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_SubtypeFilter runs the subtype filter and keyset contract
// against a fresh Postgres database.
func TestConformance_SubtypeFilter(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.SubtypeFilterConformance(t, drv)
}
