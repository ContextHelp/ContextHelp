package service_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestTextBlobs_SQLite(t *testing.T) {
	servicetest.RunTextBlobs(t, storageutil.NewTestDriver(t))
}
