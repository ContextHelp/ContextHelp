//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_PageNote runs the cross-driver page note contract
// (the table, the keyed replace, the restricted viewer's refusal)
// against a fresh Postgres database.
func TestConformance_PageNote(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.PageNoteConformance(t, drv)
}
