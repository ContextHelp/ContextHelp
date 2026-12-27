//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
)

// TestPostgres_KeywordMatches runs what full text adds beside a vector leg
// against a fresh database: codes found, look-alikes left out.
func TestPostgres_KeywordMatches(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	servicetest.RunKeywordMatches(t, drv)
}

// TestPostgres_KeywordMatchesRestricted runs the same matches for a
// restricted viewer against a fresh database.
func TestPostgres_KeywordMatchesRestricted(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	servicetest.RunKeywordMatchesRestricted(t, drv)
}
