package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Step B hangs a node off the root step A made. A runs again and B does not:
// the root is rebuilt, B's node stays, and B's edge to the root comes back.
func TestReanalyzeKeepsEdgesOfAStepNoLongerRunOnASharedRoot(t *testing.T) {
	stamp := func(step string) map[string]any { return map[string]any{storage.ProducedByKey: step} }
	root := storage.GraphNode{ID: "o/summary/0", NodeType: storage.NodeTypeSummary, Label: "root", Metadata: stamp("a")}
	child := storage.GraphNode{ID: "o/tag/0", NodeType: storage.NodeTypeTag, Label: "t", Metadata: stamp("b")}
	edge := storage.GraphEdge{ID: "e1", FromID: root.ID, ToID: child.ID, EdgeType: storage.EdgeTypeReferences, Metadata: stamp("b")}
	obj := &storage.KnowledgeObject{ID: "o", Graph: &storage.ObjectGraph{Stamped: true, Nodes: []storage.GraphNode{root, child}, Edges: []storage.GraphEdge{edge}}}

	g, held := reanalyzeGraph(obj, map[string]bool{"Graph": true}, map[string]bool{"a": true})
	require.NotNil(t, g.FindNode(child.ID), "the node of the step that does not run was dropped")
	assert.Nil(t, g.FindNode(root.ID))

	g.Nodes = append(g.Nodes, storage.GraphNode{ID: root.ID, NodeType: root.NodeType, Label: root.Label, Metadata: stamp("a")})
	reattachHeldEdges(g, held)
	require.Len(t, g.Edges, 1, "the edge of the step that does not run was lost with the root")
	assert.Equal(t, "e1", g.Edges[0].ID)
}
