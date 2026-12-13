//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_SuggestFeedback runs the cross-driver suggestion
// feedback contract against a fresh Postgres database.
func TestConformance_SuggestFeedback(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.SuggestFeedbackConformance(t, drv)
}
