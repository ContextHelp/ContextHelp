package jobs

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// hiddenObjectsDriver is driver as a principal that sees no object.
type hiddenObjectsDriver struct{ storage.StorageDriver }

func (d hiddenObjectsDriver) Objects() storage.ObjectStore {
	return hiddenObjects{d.StorageDriver.Objects()}
}

type hiddenObjects struct{ storage.ObjectStore }

func (hiddenObjects) Get(context.Context, string) (*storage.KnowledgeObject, error) {
	return nil, storage.ErrNotFound
}

// partOfEnv is a pool over a store holding a list, a page and an item.
func partOfEnv(t *testing.T) (*WorkerPool, storage.StorageDriver) {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	now := time.Now().UTC().Truncate(time.Second)
	for _, o := range []struct{ id, typ string }{{"po-list", taxonomy.TypeList}, {"po-page", "url"}, {"po-item", "text"}} {
		require.NoError(t, driver.Objects().Create(context.Background(), &storage.KnowledgeObject{
			ID: o.id, Type: o.typ, Status: storage.ObjectStatusActive, ContentHash: "sha256:" + o.id, CreatedAt: now, UpdatedAt: now,
		}))
	}
	pool, _ := processPool(driver, 1)
	return pool, driver
}

func linksOf(t *testing.T, driver storage.StorageDriver, ids ...string) []string {
	t.Helper()
	var out []string
	for _, id := range ids {
		edges, err := driver.Edges().ListFrom(context.Background(), storage.EdgeEndpointObject, id)
		require.NoError(t, err)
		for _, e := range edges {
			out = append(out, e.FromID+" "+e.EdgeType+" "+e.ToID)
		}
	}
	slices.Sort(out)
	return out
}

// An item job no principal submitted links its result into the list it
// names: the list contains its item.
func TestLinkPartOf_NoPrincipalItemJobJoinsItsList(t *testing.T) {
	pool, driver := partOfEnv(t)
	pool.linkPartOf(context.Background(), &storage.Job{ID: "j1", UserListOf: "po-list"}, "po-item")
	assert.Equal(t, []string{"po-item contained-in po-list", "po-list contains po-item"}, linksOf(t, driver, "po-list", "po-item"))
}

// A job attached to an object that is not a list links its result
// part-of it, has-part back.
func TestLinkPartOf_AttachedJobIsPartOf(t *testing.T) {
	pool, driver := partOfEnv(t)
	pool.linkPartOf(context.Background(), &storage.Job{ID: "j1", UserPartOf: "po-page"}, "po-item")
	assert.Equal(t, []string{"po-item part-of po-page", "po-page has-part po-item"}, linksOf(t, driver, "po-page", "po-item"))
}

// Only an item job puts its result into a list. A job that is not one
// whose part-of object is a list links nothing (no contains, no part-of),
// and an item job whose list-of object is not a list links nothing
// either: a job that reaches the worker past the service's refusal still
// cannot add a member to a list.
func TestLinkPartOf_OnlyItemJobsJoinAList(t *testing.T) {
	for name, job := range map[string]*storage.Job{
		"attached to a list":      {ID: "j1", UserPartOf: "po-list"},
		"attached to a list, prn": {ID: "j1", UserPartOf: "po-list", UserPrincipal: "prn_w"},
		"list of a non-list":      {ID: "j1", UserListOf: "po-page"},
	} {
		t.Run(name, func(t *testing.T) {
			pool, driver := partOfEnv(t)
			pool.SetJobScope(func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
				return ctx, driver, nil
			})
			pool.linkPartOf(context.Background(), job, "po-item")
			assert.Empty(t, linksOf(t, driver, "po-list", "po-page", "po-item"))
		})
	}
}

// A job no principal submitted whose parent is gone links nothing.
func TestLinkPartOf_NoPrincipalMissingParentLinksNothing(t *testing.T) {
	pool, driver := partOfEnv(t)
	pool.linkPartOf(context.Background(), &storage.Job{ID: "j1", UserListOf: "po-gone"}, "po-item")
	assert.Empty(t, linksOf(t, driver, "po-list", "po-item", "po-gone"))
}

// A principal's job links only while that principal sees the parent:
// unreadable through its scope, or a scope that does not resolve, links
// nothing and the job is not failed for it.
func TestLinkPartOf_ParentUnreadableLinksNothing(t *testing.T) {
	for name, scope := range map[string]JobScopeFunc{
		"parent hidden": func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
			return ctx, nil, nil
		},
		"principal unresolved": func(ctx context.Context, _ *storage.Job) (context.Context, storage.StorageDriver, error) {
			return ctx, nil, errors.New("principal not in the registry")
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool, driver := partOfEnv(t)
			pool.SetJobScope(func(ctx context.Context, job *storage.Job) (context.Context, storage.StorageDriver, error) {
				ctx, _, err := scope(ctx, job)
				return ctx, hiddenObjectsDriver{driver}, err
			})
			pool.linkPartOf(context.Background(), &storage.Job{ID: "j1", UserListOf: "po-list", UserPrincipal: "prn_w"}, "po-item")
			assert.Empty(t, linksOf(t, driver, "po-list", "po-item"))
		})
	}
}
