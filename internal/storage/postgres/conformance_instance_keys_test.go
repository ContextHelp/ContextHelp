//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_InstanceKeys runs the cross-driver instance key
// contract against a fresh Postgres database.
func TestConformance_InstanceKeys(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.InstanceKeysConformance(t, drv)
}
