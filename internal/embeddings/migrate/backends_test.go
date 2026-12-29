package migrate_test

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const stubID = "stub-embed@1"

// forEachBackend runs fn on SQLite and, with POSTGRES_DSN set, on a fresh
// Postgres database.
func forEachBackend(t *testing.T, fn func(*testing.T, storage.StorageDriver)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { fn(t, storageutil.NewTestDriver(t)) })
	t.Run("postgres", func(t *testing.T) { fn(t, newPostgres(t)) })
}

func newPostgres(t *testing.T) storage.StorageDriver {
	t.Helper()
	base := os.Getenv("POSTGRES_DSN")
	if base == "" {
		t.Skip("POSTGRES_DSN not set")
	}
	admin, err := sql.Open("postgres", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("ctxt_migrate_%d_%04d", time.Now().UnixNano(), rand.Intn(10000)) // #nosec G404 -- test database name
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)") })
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	d, err := postgres.New(u.String(), storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	return d
}

type stubEnv struct {
	drv  storage.StorageDriver
	reg  *registry.Store
	stub *embeddingtest.OllamaStub
}

func newStubEnv(t *testing.T, drv storage.StorageDriver) *stubEnv {
	t.Helper()
	reg, err := registry.ForDriver(drv)
	if err != nil {
		t.Fatal(err)
	}
	e := &stubEnv{drv: drv, reg: reg, stub: embeddingtest.NewOllamaStub(t)}
	m := e.stub.Model(stubID, false)
	registerModel(t, drv, reg, m)
	return e
}

func (e *stubEnv) object(t *testing.T, id, text string) {
	t.Helper()
	(&fixture{drv: e.drv}).object(t, id, text)
}

func (e *stubEnv) runner() *migrate.Runner {
	return &migrate.Runner{
		Models: e.reg, Objects: e.drv.Objects(), Store: e.drv.Embeddings(),
		Resolver: embeddings.NewProviderResolver(&embeddings.Resolver{
			LookupEnv: func(string) (string, bool) { return "", false },
		}),
	}
}

func (e *stubEnv) rows(t *testing.T, objectID string) []storage.ObjectVector {
	t.Helper()
	vs, err := e.drv.Embeddings().Get(context.Background(), objectID, stubID)
	if err != nil {
		t.Fatal(err)
	}
	return vs
}
