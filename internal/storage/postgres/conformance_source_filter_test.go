//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ObjectSourceFilter runs the cross-driver ObjectFilter.Source
// contract against a fresh Postgres database.
func TestConformance_ObjectSourceFilter(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ObjectSourceFilterConformance(t, drv)
}
