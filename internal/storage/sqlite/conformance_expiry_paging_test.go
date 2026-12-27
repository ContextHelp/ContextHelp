package sqlite_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestConformance_ExpiryPaging(t *testing.T) {
	storagetest.ExpiryPagingConformance(t, storageutil.NewTestDriver(t))
}
