package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_InstanceKeys runs the cross-driver instance key
// contract against a fresh SQLite database.
func TestConformance_InstanceKeys(t *testing.T) {
	storagetest.InstanceKeysConformance(t, newTestDriver(t))
}
