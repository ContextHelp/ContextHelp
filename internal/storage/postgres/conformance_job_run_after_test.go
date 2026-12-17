//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobRunAfter runs the cross-driver job wait contract
// against a fresh Postgres database.
func TestConformance_JobRunAfter(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobRunAfterConformance(t, drv)
}
