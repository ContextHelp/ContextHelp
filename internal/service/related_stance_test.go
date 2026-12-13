package service_test

import (
	"context"
	"database/sql"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// setStance gives object id the owner's stance s.
func (f *relatedFixture) setStance(id string, s storage.Stance) {
	f.t.Helper()
	_, err := f.Drv.Objects().SetStance(f.ctx, id, storage.StanceUpdate{
		Next: storage.StancePtr(s), By: storage.OwnerPrincipal, At: relatedBase,
	})
	require.NoError(f.t, err)
}

// stances maps each hit to its stance, "" for none.
func stances(res *service.RelatedResult) map[string]storage.Stance {
	out := map[string]storage.Stance{}
	for _, h := range res.Hits {
		var s storage.Stance
		if h.Stance != nil {
			s = *h.Stance
		}
		out[h.Object.ID] = s
	}
	return out
}

// The owner gets their own stance on every row, whichever leg found it;
// a row without one has none.
func TestRelatedToDraft_OwnerGetsOwnStance(t *testing.T) {
	f := newRelatedFixture(t, true)
	f.object("src", relatedURL, 1, nil, nil)
	f.object("men", "", 1, []string{"person/ada"}, nil)
	f.object("exact", "", 1, nil, servicetest.QueryVector)
	f.object("plain", relatedURL, 2, nil, nil)
	f.setStance("src", storage.StanceAgree)
	f.setStance("men", storage.StanceLeanDisagree)
	f.setStance("exact", storage.StanceNeutral)

	res := f.related(service.RelatedRequest{
		URL: relatedURL, Title: "Orbital", Content: "zephyr", Mentions: []string{"@person.ada"},
	})
	assert.True(t, res.Owner)
	assert.Equal(t, []hit{
		{"src", service.RelatedSameSource},
		{"plain", service.RelatedSameSource},
		{"men", service.RelatedSharedMention},
		{"exact", service.RelatedSimilar},
	}, hits(res))
	assert.Equal(t, map[string]storage.Stance{
		"src": storage.StanceAgree, "plain": "", "men": storage.StanceLeanDisagree, "exact": storage.StanceNeutral,
	}, stances(res))
}

// A restricted viewer, even one whose grant shows every field, gets the
// rows it sees and no stance on any of them: neither the hit's Stance
// nor the stance its Object carries from the store, so no surface that
// serializes the object hands the owner's stance on.
func TestRelatedToDraft_RestrictedViewerGetsNoStance(t *testing.T) {
	f := newRelatedFixture(t, false)
	f.object("src", relatedURL, 1, nil, nil)
	f.object("men", "", 1, []string{"person/ada"}, nil)
	f.setStance("src", storage.StanceAgree)
	f.setStance("men", storage.StanceDisagree)

	p := sharing.Policy{Name: "all", Data: "type==note", Fields: map[string][]string{"*": {"*"}}}
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn-colleague", Grants: []sharing.Grant{{ID: "g", Audience: "a", Policy: p}}})
	require.NoError(t, err)
	res, err := f.Svc.RelatedToDraft(sharing.WithViewer(context.Background(), v), service.RelatedRequest{
		URL: relatedURL, Mentions: []string{"@person.ada"},
	}, f.Sem)
	require.NoError(t, err)
	assert.False(t, res.Owner)
	require.Equal(t, []hit{{"src", service.RelatedSameSource}, {"men", service.RelatedSharedMention}}, hits(res))
	for _, h := range res.Hits {
		assert.Nil(t, h.Stance, h.Object.ID)
		assert.Nil(t, h.Object.Stance, h.Object.ID)
		assert.Nil(t, h.Object.StanceHistory, h.Object.ID)
	}
}

// countingDriver counts the object reads a request makes.
type countingDriver struct {
	storage.StorageDriver
	objs *countingObjects
}

func (d countingDriver) Objects() storage.ObjectStore { return d.objs }

// DB exposes the wrapped driver's handle to the model registry.
func (d countingDriver) DB() *sql.DB {
	return d.StorageDriver.(interface{ DB() *sql.DB }).DB()
}

// countingObjects counts every read; perRow counts the reads of one
// object (Get, StanceHistory).
type countingObjects struct {
	storage.ObjectStore
	reads, perRow atomic.Int32
}

func (o *countingObjects) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	o.reads.Add(1)
	o.perRow.Add(1)
	return o.ObjectStore.Get(ctx, id)
}

func (o *countingObjects) StanceHistory(ctx context.Context, id string) ([]storage.StanceChange, error) {
	o.reads.Add(1)
	o.perRow.Add(1)
	return o.ObjectStore.StanceHistory(ctx, id)
}

func (o *countingObjects) List(ctx context.Context, f storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	o.reads.Add(1)
	return o.ObjectStore.List(ctx, f)
}

func (o *countingObjects) ListBySQL(ctx context.Context, where string, args []any, f storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	o.reads.Add(1)
	return o.ObjectStore.ListBySQL(ctx, where, args, f)
}

func (o *countingObjects) MatchBySQL(ctx context.Context, ids []string, preds []storage.SQLPredicate) (map[string][]bool, error) {
	o.reads.Add(1)
	return o.ObjectStore.MatchBySQL(ctx, ids, preds)
}

func (o *countingObjects) VectorSearch(ctx context.Context, q storage.VectorQuery, f storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	o.reads.Add(1)
	return o.ObjectStore.VectorSearch(ctx, q, f)
}

// The stance rides on the rows the legs already read: no read per row,
// and the reads a request makes do not grow with the rows it returns.
func TestRelatedToDraft_StanceReadsNoRowByRow(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	objs := &countingObjects{ObjectStore: base.Objects()}
	f := &relatedFixture{
		HybridFixture: servicetest.NewHybridFixture(t, countingDriver{StorageDriver: base, objs: objs}, true),
		t:             t,
		ctx:           sharing.WithViewer(context.Background(), sharing.Unrestricted),
	}
	f.embedder(false)
	req := service.RelatedRequest{
		URL: relatedURL, Title: "Orbital", Content: "zephyr", Mentions: []string{"@person.ada"}, Limit: service.RelatedMaxLimit,
	}
	seed := func(prefix string) {
		for i, s := range storage.Stances[:3] {
			id := prefix + string(rune('a'+i))
			f.object(id+"-src", relatedURL, i+1, nil, nil)
			f.object(id+"-men", "", i+1, []string{"person/ada"}, nil)
			f.object(id+"-sim", "", i+1, nil, servicetest.QueryVector)
			for _, leg := range []string{"-src", "-men", "-sim"} {
				f.setStance(id+leg, s)
			}
		}
	}
	measure := func() (int32, int32, *service.RelatedResult) {
		objs.reads.Store(0)
		objs.perRow.Store(0)
		res := f.related(req)
		return objs.reads.Load(), objs.perRow.Load(), res
	}

	seed("one-")
	few, perRow, res := measure()
	require.Len(t, res.Hits, 9)
	assert.Zero(t, perRow)
	seed("two-")
	many, perRow, res := measure()
	require.Len(t, res.Hits, 18)
	assert.Zero(t, perRow)
	assert.Equal(t, few, many, "reads grew with the rows returned")
	for _, h := range res.Hits {
		assert.NotNil(t, h.Stance, h.Object.ID)
	}
}
