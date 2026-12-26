//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
)

// TestPostgres_ServiceTextBlobs runs externalized cosmetic variants
// through the service and worker write paths against Postgres.
func TestPostgres_ServiceTextBlobs(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	servicetest.RunTextBlobs(t, drv)
}
