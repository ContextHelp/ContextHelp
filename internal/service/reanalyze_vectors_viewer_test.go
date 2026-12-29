package service

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	psteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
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

// A re-analysis queues the object when only its masked embedding failed. A
// failed main call writes nothing, so there is nothing to queue.
func TestReanalyzeObject_FailedEmbeddingIsQueued(t *testing.T) {
	const address = "sam.lee@acme.example"
	for _, tc := range []struct {
		name    string
		fails   func(input string) bool
		vectors int
		waiting map[string]int
	}{
		{"masked call fails", func(in string) bool { return !strings.Contains(in, address) }, 1, map[string]int{"stub-embed@1": 1}},
		{"main call fails", func(string) bool { return true }, 0, map[string]int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := embeddingtest.NewOllamaStub(t)
			stub.AnswerBy(func(in string) string {
				if tc.fails(in) {
					return embeddingtest.AnswerZero
				}
				return embeddingtest.AnswerVector
			})
			model := stub.Model("stub-embed@1", false)
			embed := psteps.NewEmbeddingGenerator(embeddingtest.Models{model}, embeddings.NewProviderResolver(&embeddings.Resolver{
				LookupEnv: func(string) (string, bool) { return "", false },
			}), psteps.WithMaskedVariant(true))
			svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger(), embed})
			reg, err := registry.ForDriver(driver)
			require.NoError(t, err)
			require.NoError(t, reg.Register(ownerCtx(), model, false))
			require.NoError(t, driver.Embeddings().EnsureIndex(ownerCtx(), embeddings.SpecFor(model)))
			now := time.Now()
			require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{ID: "card", Type: "text",
				RawContent: "write to " + address, Pipeline: "regr@v0", CreatedAt: now, UpdatedAt: now}))

			_, _, err = svc.ReanalyzeObject(ownerCtx(), "card")
			if tc.vectors == 0 {
				require.ErrorIs(t, err, upgrade.ErrProviderFailed)
			} else {
				require.NoError(t, err)
			}
			assert.Len(t, vectorsOf(t, driver, "card", model.ModelID), tc.vectors)
			waiting, err := migrate.Waiting(ownerCtx(), driver.Jobs())
			require.NoError(t, err)
			assert.Equal(t, tc.waiting, waiting)
		})
	}
}
