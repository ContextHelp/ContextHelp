//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ObjectContentScope runs the cross-driver content scope
// filter contract against a fresh Postgres database.
func TestConformance_ObjectContentScope(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ObjectContentScopeConformance(t, drv)
}
