//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
)

func TestPostgres_ServiceExpiryOriginals(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	servicetest.RunExpiryOriginals(t, drv, drv.DB())
}
