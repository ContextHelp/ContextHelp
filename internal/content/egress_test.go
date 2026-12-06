package content

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func personalObj(id string) *storage.KnowledgeObject {
	o := obj(id, "private")
	o.Classes = []string{storage.ClassPersonal}
	return o
}

func nodePersonalObj(id string) *storage.KnowledgeObject {
	o := obj(id, "private section")
	n := storage.GraphNode{ID: id + "/section/0", NodeType: storage.NodeTypeSection}
	storage.SetNodeClasses(&n, []string{storage.ClassPersonal})
	o.Graph = &storage.ObjectGraph{Nodes: []storage.GraphNode{n}}
	return o
}

func encryptedObj(id string) *storage.KnowledgeObject {
	o := obj(id, "sealed")
	o.Encrypted = true
	return o
}

func ids(objs []*storage.KnowledgeObject) []string {
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, o.ID)
	}
	return out
}

// A hosted backend never receives personal-class (object or part) or
// encrypted objects by default; they are counted as dropped.
func TestEgress_HostedDropsPersonalAndEncrypted(t *testing.T) {
	in := []*storage.KnowledgeObject{obj("plain", "ok"), personalObj("p1"), nodePersonalObj("p2"), encryptedObj("e1")}
	kept, dropped := Egress{Hosted: true}.Filter(in)
	assert.Equal(t, []string{"plain"}, ids(kept))
	assert.Equal(t, 3, dropped)
}

// A local backend sees everything the caller can read.
func TestEgress_LocalKeepsAll(t *testing.T) {
	in := []*storage.KnowledgeObject{obj("plain", "ok"), personalObj("p1"), nodePersonalObj("p2"), encryptedObj("e1")}
	kept, dropped := Egress{Hosted: false}.Filter(in)
	assert.Len(t, kept, 4)
	assert.Zero(t, dropped)
}

// The owner lifts each default drop explicitly, and only that one.
func TestEgress_OwnerAllowances(t *testing.T) {
	in := []*storage.KnowledgeObject{personalObj("p1"), nodePersonalObj("p2"), encryptedObj("e1")}

	kept, _ := Egress{Hosted: true, AllowClasses: []string{"personal"}}.Filter(in)
	assert.Equal(t, []string{"p1", "p2"}, ids(kept), "allow_classes personal sends personal, not encrypted")

	kept, _ = Egress{Hosted: true, AllowEncrypted: true}.Filter(in)
	assert.Equal(t, []string{"e1"}, ids(kept), "allow_encrypted sends encrypted, not personal")

	both := obj("pe", "x")
	both.Classes, both.Encrypted = []string{"personal"}, true
	kept, _ = Egress{Hosted: true, AllowClasses: []string{"personal"}}.Filter([]*storage.KnowledgeObject{both})
	assert.Empty(t, kept, "an encrypted personal object needs both allowances")

	// Other classes are not part of the default drop.
	other := obj("fin", "x")
	other.Classes = []string{"financial"}
	kept, _ = Egress{Hosted: true}.Filter([]*storage.KnowledgeObject{other})
	assert.Len(t, kept, 1)
}
