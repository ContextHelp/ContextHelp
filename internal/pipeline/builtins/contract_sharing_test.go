package builtins

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// renderedUnder renders an object produced by the pipeline of chain under
// a policy projecting only fields, with the steps' real contracts as
// provenance.
func renderedUnder(t *testing.T, chain []pipeline.PipelineStep, fields ...string) *storage.KnowledgeObject {
	t.Helper()
	contracts := make([]sharing.StepContract, 0, len(chain))
	for _, st := range chain {
		c := st.Contract()
		contracts = append(contracts, sharing.StepContract{Name: st.Name(), Requires: c.Requires, Produces: c.Produces})
	}
	plan := func(string) ([]sharing.StepContract, bool) { return contracts, true }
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
		Sections: []storage.Section{{Title: "Segment 1", Content: "first"}},
		Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{
			{ID: "obj1/artifact/1", NodeType: storage.NodeTypeArtifact, Content: "staged item"},
		}},
	}
	return sharing.Render(v, obj, []bool{true}, plan).Object
}

// A field a step produces is shown only when that step's inputs are
// projected: the Produces a step declares decides what a policy shows.
// Each case fails without the Produces correction the declared-writes
// test forced; the other corrections (pdf_extractor and office_extractor
// Metadata, ibr_fetcher ContentType) change no visibility. The last case
// pins a removed declaration: a diarizer that produces no Sections no
// longer constrains them.
func TestCorrectedProducesGovernVisibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		chain  []pipeline.PipelineStep
		fields []string
		shown  func(*storage.KnowledgeObject) bool
		want   bool
	}{
		{"ocr tags hidden without content", []pipeline.PipelineStep{steps.NewOCRExtractor()}, []string{"tags"}, hasTags, false},
		{"aligner metadata hidden without metadata", []pipeline.PipelineStep{steps.NewTimestampAligner()}, []string{"title"}, hasMetadata, false},
		{"item enqueuer graph shown with metadata", []pipeline.PipelineStep{steps.NewItemEnqueuer()}, []string{"graph", "metadata"}, hasGraph, true},
		{"batch enqueuer graph shown with metadata", []pipeline.PipelineStep{steps.NewBatchEnqueuer()}, []string{"graph", "metadata"}, hasGraph, true},
		{"email enqueuer graph shown with metadata", []pipeline.PipelineStep{steps.NewEmailEnqueuer()}, []string{"graph", "metadata"}, hasGraph, true},
		{"diarizer leaves sections to the aligner", []pipeline.PipelineStep{steps.NewSpeakerDiarizer(true), steps.NewTimestampAligner()}, []string{"sections", "metadata"}, hasSections, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.shown(renderedUnder(t, tc.chain, tc.fields...)); got != tc.want {
				t.Fatalf("shown under %v = %v, want %v", tc.fields, got, tc.want)
			}
		})
	}
}

func hasTags(o *storage.KnowledgeObject) bool     { return len(o.Tags) > 0 }
func hasMetadata(o *storage.KnowledgeObject) bool { return len(o.Metadata) > 0 }
func hasSections(o *storage.KnowledgeObject) bool { return len(o.Sections) > 0 }
func hasGraph(o *storage.KnowledgeObject) bool    { return o.Graph != nil && len(o.Graph.Nodes) > 0 }
