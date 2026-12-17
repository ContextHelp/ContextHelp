//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_Elements runs the element capture contract against a
// fresh Postgres database.
func TestConformance_Elements(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ElementsConformance(t, drv)
}
