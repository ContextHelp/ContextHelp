package builtins

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// renderedUnder renders an object produced by step under a policy
// projecting only fields, with the step's real contract as provenance.
func renderedUnder(t *testing.T, step pipeline.PipelineStep, fields ...string) *storage.KnowledgeObject {
	t.Helper()
	c := step.Contract()
	plan := func(string) ([]sharing.StepContract, bool) {
		return []sharing.StepContract{{Name: step.Name(), Requires: c.Requires, Produces: c.Produces}}, true
	}
	p := sharing.Policy{Name: "p", Data: "type==note", Fields: map[string][]string{"*": fields}}
	v, err := sharing.Compile(sharing.Input{
		PrincipalID: "prn_contract",
		Grants:      []sharing.Grant{{ID: "g1", Audience: p.Name, Policy: p}},
	})
	require.NoError(t, err)
	obj := &storage.KnowledgeObject{
		ID: "obj1", Type: "note", Pipeline: "p", RawContent: "text", ContentType: "text/plain",
		Metadata: map[string]any{"title": "T", "k": "v"},
		Tags:     []storage.Tag{{Label: "needs-review"}},
		Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{
			{ID: "obj1/artifact/1", NodeType: storage.NodeTypeArtifact, Content: "staged item"},
		}},
	}
	return sharing.Render(v, obj, []bool{true}, plan).Object
}

// A field a step produces is shown only when that step's inputs are
// projected: the Produces a step declares decides what a policy shows.
// Each case is a declaration the declared-writes test corrected.
func TestCorrectedProducesGovernVisibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		step   pipeline.PipelineStep
		fields []string
		shown  func(*storage.KnowledgeObject) bool
		want   bool
	}{
		{"ocr tags hidden without content", steps.NewOCRExtractor(), []string{"tags"}, hasTags, false},
		{"ocr tags shown with content", steps.NewOCRExtractor(), []string{"tags", "content"}, hasTags, true},
		{"pdf metadata shown", steps.NewPDFExtractor(), []string{"metadata"}, hasMetadata, true},
		{"office metadata shown", steps.NewOfficeExtractor(), []string{"metadata"}, hasMetadata, true},
		{"aligner metadata hidden without metadata", steps.NewTimestampAligner(), []string{"title"}, hasMetadata, false},
		{"aligner metadata shown with metadata", steps.NewTimestampAligner(), []string{"metadata"}, hasMetadata, true},
		{"item enqueuer graph hidden without metadata", steps.NewItemEnqueuer(), []string{"graph"}, hasGraph, false},
		{"item enqueuer graph shown with metadata", steps.NewItemEnqueuer(), []string{"graph", "metadata"}, hasGraph, true},
		{"batch enqueuer graph hidden without metadata", steps.NewBatchEnqueuer(), []string{"graph"}, hasGraph, false},
		{"batch enqueuer graph shown with metadata", steps.NewBatchEnqueuer(), []string{"graph", "metadata"}, hasGraph, true},
		{"email enqueuer graph hidden without metadata", steps.NewEmailEnqueuer(), []string{"graph"}, hasGraph, false},
		{"email enqueuer graph shown with metadata", steps.NewEmailEnqueuer(), []string{"graph", "metadata"}, hasGraph, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.shown(renderedUnder(t, tc.step, tc.fields...)); got != tc.want {
				t.Fatalf("shown under %v = %v, want %v", tc.fields, got, tc.want)
			}
		})
	}
}

func hasTags(o *storage.KnowledgeObject) bool     { return len(o.Tags) > 0 }
func hasMetadata(o *storage.KnowledgeObject) bool { return len(o.Metadata) > 0 }
func hasGraph(o *storage.KnowledgeObject) bool    { return o.Graph != nil && len(o.Graph.Nodes) > 0 }
