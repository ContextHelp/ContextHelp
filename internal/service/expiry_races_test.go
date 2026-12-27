package service_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestExpiryRaces_SQLite(t *testing.T) {
	servicetest.RunExpiryRaces(t, storageutil.NewTestDriver(t))
}
