package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A restricted writer's run keeps the vectors it computed: whether the
// stored body is still the one written is judged on the stored row, not
// on the viewer's rendered copy of it, which a policy may mask or cut.
func TestStoreVectors_RestrictedViewerKeepsVectors(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	rbSeed(t, driver, "rb-1", "doc:1")
	row := regrGet(t, driver, "rb-1")
	row.RawContent = "write to sam.lee@acme.example"
	require.NoError(t, driver.Objects().Update(ownerCtx(), row))

	viewer, err := sharing.Compile(sharing.Input{PrincipalID: "prn_vectors", Grants: []sharing.Grant{{ID: "g", Audience: "a", Policy: sharing.Policy{
		Name: "vectors", Data: "type==" + row.Type, Fields: map[string][]string{"*": {sharing.FieldAll}},
		Redact: sharing.Redact{Mask: []string{"email"}},
	}}}})
	require.NoError(t, err)

	draft := &storage.KnowledgeObject{ID: "rb-1", Vectors: []storage.ObjectVector{{ModelID: rbModel, Vector: []float32{0, 0, 1}}}}
	svc.storeVectors(sharing.WithViewer(ownerCtx(), viewer), draft, row, false)

	vs := vectorsOf(t, driver, "rb-1", rbModel)
	require.Len(t, vs, 1)
	assert.Equal(t, []float32{0, 0, 1}, vs[0].Vector)
}
