//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobPrincipal runs the job principal contract against a
// fresh Postgres database.
func TestConformance_JobPrincipal(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobPrincipalConformance(t, drv)
}
