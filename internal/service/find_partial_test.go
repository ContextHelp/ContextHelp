package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Beside a vector leg, full text also finds what holds a code the question
// names, or three in four of its content words. Nothing below that joins the
// ranking: one shared word is noise beside the vector leg's hits.
func TestFindHybridKeywordMatchesBesideVectors(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	// None of these but "vec" has a vector: full text alone finds them.
	seedTexts(t, drv, map[string]string{
		"vec":   "Tenants may keep two cats.",
		"most":  "The boiler warranty ends in June.",
		"half":  "The boiler room key hangs by the door.",
		"code":  "Ticket SUP-4411 was closed.",
		"other": "Ticket SUP-4412 was closed.",
	})
	fx := servicetest.NewHybridFixture(t, drv, true)
	require.NoError(t, drv.Embeddings().Put(ctx, "vec", []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: servicetest.QueryVector}}))
	find := func(t *testing.T, q string) []string {
		t.Helper()
		return findIDs(t, fx, service.FindRequest{Query: q})
	}

	t.Run("three content words of four", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"vec", "most"}, find(t, "Does the boiler warranty end in June?"))
	})
	t.Run("a code inside a question", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"vec", "code"}, find(t, "Who is handling SUP-4411 right now?"))
	})
	t.Run("a quoted query requires every word", func(t *testing.T) {
		assert.Equal(t, []string{"vec"}, find(t, `"SUP-4411 boiler"`))
	})
}

// A keyword match that holds every word goes above a partial one, however
// well the shorter text scores.
func TestFindHybridFullerKeywordMatchFirst(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	seedTexts(t, drv, map[string]string{
		"vec":     "Tenants may keep two cats.",
		"full":    "Boiler warranty: the landlord says it may end in June, after the yearly service visit that is booked for the whole building.",
		"partial": "Boiler warranty June.",
	})
	fx := servicetest.NewHybridFixture(t, drv, true)
	require.NoError(t, drv.Embeddings().Put(ctx, "vec", []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: servicetest.QueryVector}}))
	res, err := fx.Svc.Find(ctx, service.FindRequest{Query: "boiler warranty landlord June", Trace: true}, fx.Sem)
	require.NoError(t, err)
	ranks := map[string]int{}
	for _, c := range res.Trace.Candidates {
		ranks[c.ID] = c.FTSRank
	}
	assert.Equal(t, map[string]int{"vec": 0, "full": 1, "partial": 2}, ranks)
}
