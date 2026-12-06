package content

import (
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// defaultHostedDrop are the content classes a hosted backend is never sent
// unless the owner allows them (ADR-090 §10).
var defaultHostedDrop = []string{storage.ClassPersonal}

// Egress is what the model's backend may be sent. A local backend sees
// everything the caller can read; a hosted one is not sent the default
// drop classes, nor encrypted objects, unless allowed.
type Egress struct {
	// Hosted reports a third-party backend.
	Hosted bool
	// AllowClasses are classes of the default drop that are sent anyway.
	AllowClasses []string
	// AllowEncrypted sends encrypted objects.
	AllowEncrypted bool
}

// ObjectClasses are the content classes of obj: its own and those of
// every part (graph node) that carries some.
func ObjectClasses(obj *storage.KnowledgeObject) []string {
	classes := slices.Clone(obj.Classes)
	if obj.Graph != nil {
		for _, n := range obj.Graph.Nodes {
			classes = append(classes, storage.NodeClasses(n)...)
		}
	}
	return storage.NormalizeClasses(classes)
}

// Allows reports whether obj may be sent to the backend.
func (e Egress) Allows(obj *storage.KnowledgeObject) bool {
	if !e.Hosted {
		return true
	}
	if obj.Encrypted && !e.AllowEncrypted {
		return false
	}
	for _, c := range ObjectClasses(obj) {
		if slices.Contains(defaultHostedDrop, c) && !slices.Contains(e.AllowClasses, c) {
			return false
		}
	}
	return true
}

// Filter returns the objects the backend may be sent, in order, and the
// number it keeps back.
func (e Egress) Filter(objs []*storage.KnowledgeObject) (kept []*storage.KnowledgeObject, dropped int) {
	for _, o := range objs {
		if e.Allows(o) {
			kept = append(kept, o)
		} else {
			dropped++
		}
	}
	return kept, dropped
}
