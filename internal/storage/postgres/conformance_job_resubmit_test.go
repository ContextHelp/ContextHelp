//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobResubmit runs the cross-driver job resubmit contract
// against a fresh Postgres database.
func TestConformance_JobResubmit(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobResubmitConformance(t, drv)
}
