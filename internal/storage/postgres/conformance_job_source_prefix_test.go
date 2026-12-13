//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobFilterSourcePrefix runs the job source-prefix filter
// contract against a fresh Postgres database.
func TestConformance_JobFilterSourcePrefix(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobSourcePrefixConformance(t, drv)
}
