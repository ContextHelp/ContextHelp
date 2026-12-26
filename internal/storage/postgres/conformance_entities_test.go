//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_ThinEntity runs the cross-driver thin-entity round trip
// against a fresh Postgres database.
func TestConformance_ThinEntity(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.ThinEntityConformance(t, drv)
}

// TestConformance_EntityQuery runs the cross-driver entity search and
// resolve contract against a fresh Postgres database.
func TestConformance_EntityQuery(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.EntityQueryConformance(t, drv)
}

// TestConformance_PendingEntities runs the cross-driver approval queue
// contract against a fresh Postgres database.
func TestConformance_PendingEntities(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.PendingEntityConformance(t, drv)
}

// TestConformance_EntityNamespaces runs the cross-driver namespace
// listing and restriction contract against a fresh Postgres database.
func TestConformance_EntityNamespaces(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.EntityNamespaceConformance(t, drv)
}

// TestConformance_EntityIdentityKey runs the cross-driver identity-key
// contract against a fresh Postgres database.
func TestConformance_EntityIdentityKey(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.EntityIdentityKeyConformance(t, drv)
}

// TestConformance_LateralEdgeUniqueness runs the cross-driver single-edge
// contract against a fresh Postgres database.
func TestConformance_LateralEdgeUniqueness(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.LateralEdgeUniquenessConformance(t, drv)
}

func TestConformance_OrphanPlaceholder(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.OrphanPlaceholderConformance(t, drv)
}

func TestConformance_SweepWhileWriting(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.SweepWhileWritingConformance(t, drv)
}
