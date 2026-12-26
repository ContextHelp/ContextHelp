package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Partial matches join the fused ranking only when no vector leg answers.
func TestFindHybridPartialMatches(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	// "vec" is the only object with a vector, "partial" shares one word of
	// the question and has none.
	for id, text := range map[string]string{
		"vec":     "Tenants may keep two cats.",
		"partial": "Lunch is at noon on Friday.",
	} {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now,
		}))
	}
	find := func(t *testing.T, semantic bool) []string {
		t.Helper()
		fx := servicetest.NewHybridFixture(t, drv, semantic)
		if semantic {
			require.NoError(t, drv.Embeddings().Put(ctx, "vec", []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: servicetest.QueryVector}}))
		}
		res, err := fx.Svc.Find(ctx, service.FindRequest{Query: "Is there a furry friend allowed for lunch?"}, fx.Sem)
		require.NoError(t, err)
		ids := []string{}
		for _, o := range res.Objects {
			ids = append(ids, o.ID)
		}
		return ids
	}
	t.Run("no vector leg", func(t *testing.T) {
		assert.Equal(t, []string{"partial"}, find(t, false))
	})
	t.Run("vector leg answers", func(t *testing.T) {
		assert.Equal(t, []string{"vec"}, find(t, true))
	})
}

// Full-text find ranks the objects holding every word first, then those
// holding every content word, then those holding any of them.
func TestFindFullTextQuestions(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	for id, text := range map[string]string{
		"deposit":  "The deposit is refunded within 30 days.",
		"rent":     "Monthly rent is 1850, due on the first.",
		"both":     "Monthly rent is 1850. The deposit comes back after a month.",
		"sku":      "Part QX-7731-A, pallet wrap.",
		"delai":    "Le délai de paiement est de trente jours.",
		"verbatim": "When is the deposit refunded? Ask the office when it is.",
		"noise":    "Lunch order for the planning meeting.",
	} {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now,
		}))
	}
	svc := servicetest.NewHybridFixture(t, drv, false).Svc
	find := func(t *testing.T, q string) []string {
		t.Helper()
		res, err := svc.Find(ctx, service.FindRequest{Query: q, Mode: service.FindModeFTS}, servicetest.NewHybridFixture(t, drv, false).Sem)
		require.NoError(t, err)
		ids := []string{}
		for _, o := range res.Objects {
			ids = append(ids, o.ID)
		}
		return ids
	}

	t.Run("a question finds documents", func(t *testing.T) {
		got := find(t, "How much is the monthly rent for this place?")
		assert.ElementsMatch(t, []string{"rent", "both"}, got)
	})
	t.Run("all words, then all content words, then any", func(t *testing.T) {
		got := find(t, "When is the deposit refunded?")
		require.Len(t, got, 3)
		assert.Equal(t, []string{"verbatim", "deposit", "both"}, got)
	})
	t.Run("French", func(t *testing.T) {
		assert.Equal(t, []string{"delai"}, find(t, "Quel est le délai pour le paiement ?"))
	})
	t.Run("an identifier is not split into alternatives", func(t *testing.T) {
		assert.Empty(t, find(t, "QX-7731-C"))
		assert.Equal(t, []string{"sku"}, find(t, "QX-7731-C or wrap"))
	})
	t.Run("a quoted query requires every word", func(t *testing.T) {
		assert.Empty(t, find(t, `"deposit lunch"`))
		assert.Empty(t, find(t, `« loyer lunch »`))
	})
	t.Run("keywords no object holds together", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"sku", "noise"}, find(t, "pallet lunch"))
	})
}
