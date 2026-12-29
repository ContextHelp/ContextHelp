package migrate_test

import (
	"context"
	"strings"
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
		// A question asks once: it does not wait for the model to reload.
		asked := 0
		for _, in := range e.stub.Inputs() {
			if strings.Contains(in, "numbat") && !strings.Contains(in, "sightings") {
				asked++
			}
		}
		if asked != 1 {
			t.Fatalf("question asked %d times, want 1: %q", asked, e.stub.Inputs())
		}
	})
}

// A text that only embeds behind a space is migrated, and leaves the model
// working for the next object.
func TestRun_TextThatSpoilsTheModel(t *testing.T) {
	forEachBackend(t, func(t *testing.T, drv storage.StorageDriver) {
		e := newStubEnv(t, drv)
		e.object(t, "obj-1", "import os")
		e.object(t, "obj-2", "numbat sightings")
		e.stub.SpoilBy(func(in string) bool { return strings.HasPrefix(in, "import") })

		res, err := e.runner().Run(context.Background(), "job", migrate.Request{ModelID: stubID})
		if err != nil {
			t.Fatal(err)
		}
		if res.Embedded != 2 || res.Failed != 0 {
			t.Fatalf("embedded %d failed %d, want 2 and 0", res.Embedded, res.Failed)
		}
		rows := e.rows(t, "obj-1")
		if len(rows) != 1 || strings.HasPrefix(rows[0].Text, " ") {
			t.Fatalf("rows %+v, want one holding the text as stored", rows)
		}
		if e.stub.Spoiled() {
			t.Fatal("the model is left spoiled")
		}
	})
}
