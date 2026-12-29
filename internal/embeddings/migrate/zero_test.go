package migrate_test

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func stubResolver() embeddings.ProviderResolver {
	return embeddings.NewProviderResolver(&embeddings.Resolver{
		LookupEnv: func(string) (string, bool) { return "", false },
	})
}

// A zero vector is a failed object, not an embedded one.
func TestRun_ZeroVectorIsAFailure(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat sightings")
		e.stub.Answer(embeddingtest.AnswerZero)

		res, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID})
		if err != nil {
			t.Fatal(err)
		}
		if res.Embedded != 0 || res.Failed != 1 {
			t.Fatalf("embedded %d failed %d, want 0 and 1", res.Embedded, res.Failed)
		}
		if n := len(e.rows(t, "obj-1")); n != 0 {
			t.Fatalf("%d rows stored for a zero vector", n)
		}
	})
}

// A question whose vector is all zero skips the semantic leg with a
// provider error, so retrieval falls back.
func TestQuestion_ZeroVectorFallsBack(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "numbat sightings")
		if _, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID}); err != nil {
			t.Fatal(err)
		}
		e.stub.Answer(embeddingtest.AnswerZero)

		src := retrieval.SemanticSource{
			Models:   embeddingtest.Models{e.stub.Model(stubID, true)},
			Resolver: stubResolver(),
		}
		_, rep, err := src.Search(context.Background(), drv, "numbat", storage.ObjectFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Status != retrieval.SemanticProviderError {
			t.Fatalf("status %q (%s), want %q", rep.Status, rep.Notice, retrieval.SemanticProviderError)
		}
	})
}
