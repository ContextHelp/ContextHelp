package service_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestExpiryOriginals_SQLite(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	servicetest.RunExpiryOriginals(t, drv, drv.(*sqlite.Driver).DB())
}
