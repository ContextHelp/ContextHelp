package storage

import "context"

// ClaimRef names a claim and the object that holds it.
type ClaimRef struct {
	ClaimID  string
	ObjectID string
}

// ClaimCandidateStore finds the claims about an entity across objects,
// from claim_index (ADR-087 section 3). It is the claim linker's
// candidate source and a system job's tool: the driver's own store
// answers, a viewer-scoped one refuses with ErrRestrictedViewer. Both
// drivers' ObjectStore implement it.
type ClaimCandidateStore interface {
	// ClaimsByEntity returns up to limit claims, newest object first,
	// of the active objects other than excludeObject that are about one
	// of entities or about an entity merged into one of them (one
	// canonical entity, however each language named it). An entity that
	// is itself merged away is looked up as it is.
	ClaimsByEntity(ctx context.Context, entities []string, excludeObject string, limit int) ([]ClaimRef, error)
}

// ClaimEdgeStore lists the edges that touch the claims of one object:
// those whose from or to node is <objectID>/claim/<n>. A viewer-scoped
// store keeps the edges whose both ends it may see. The SQL stores'
// EdgeStore implement it.
type ClaimEdgeStore interface {
	ClaimEdges(ctx context.Context, objectID string) ([]*Edge, error)
}
