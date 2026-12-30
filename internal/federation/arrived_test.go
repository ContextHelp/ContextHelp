package federation

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const arrivedModel = "stub-embed@1"

func registerModel(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	reg, err := registry.ForDriver(drv)
	require.NoError(t, err)
	require.NoError(t, reg.Register(context.Background(), registry.Model{ModelID: arrivedModel, Provider: "ollama", Dimension: 8}, true))
}

// queued returns the objects waiting to be embedded.
func queued(t *testing.T, drv storage.StorageDriver) []string {
	t.Helper()
	jobs, _, err := drv.Jobs().List(context.Background(), storage.JobFilter{Type: migrate.JobType, Status: storage.JobPending})
	require.NoError(t, err)
	var ids []string
	for _, j := range jobs {
		req, err := migrate.Decode(j.Payload)
		require.NoError(t, err)
		require.Equal(t, arrivedModel, req.ModelID)
		ids = append(ids, req.Objects...)
	}
	slices.Sort(ids)
	return ids
}

// Every page a pull stores is queued to be embedded, an object the publisher
// edited later again; one this instance holds from elsewhere is not.
func TestPullQueuesWhatItStoresToBeEmbedded(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first"), pubObj("mine", "theirs"), pubObj("c", "third")}}
	p, dst := newPuller(t, pub, 2)
	ctx := context.Background()
	registerModel(t, dst)
	mine := makeObject("mine", "h-mine")
	require.NoError(t, dst.Objects().Create(ctx, &mine))

	_, err := p.Pull(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "c"}, queued(t, dst))

	job, err := dst.Jobs().AcquireNextAt(ctx, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NotNil(t, job)
	require.NoError(t, dst.Jobs().Complete(ctx, job.ID, ""))
	require.Empty(t, queued(t, dst), "one job for both pages")
	pub.mu.Lock()
	pub.rows = append(pub.rows, pubObj("a", "first, edited"))
	pub.mu.Unlock()
	_, err = p.Pull(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, queued(t, dst))
}

// An object that always fails does not keep the ones stored before it on the
// page from being embedded.
func TestPullQueuesWhatItStoredBeforeAFailure(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first"), pubObj("bad", "second"), pubObj("c", "third")}}
	p, dst := newPuller(t, pub, 10)
	registerModel(t, dst)
	p.SetPageNoteSealer(func(_ context.Context, objs []storage.KnowledgeObject) error {
		if objs[0].ID == "bad" {
			return errors.New("no key")
		}
		return nil
	})
	n, err := p.Pull(context.Background())
	require.ErrorContains(t, err, "no key")
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"a"}, queued(t, dst))
}

// An edit that changes the text drops the vectors of the earlier one; an edit
// that leaves the text as it was keeps them.
func TestPullDropsTheVectorsOfAnEarlierText(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first"), pubObj("b", "second")}}
	p, dst := newPuller(t, pub, 10)
	ctx := context.Background()
	registerModel(t, dst)
	_, err := p.Pull(ctx)
	require.NoError(t, err)
	require.NoError(t, dst.Embeddings().EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: arrivedModel, Dimension: 8}))
	for _, id := range []string{"a", "b"} {
		require.NoError(t, dst.Embeddings().Put(ctx, id, []storage.ObjectVector{{ModelID: arrivedModel, Vector: []float32{1, 0, 0, 0, 0, 0, 0, 0}, Text: id}}))
	}
	same := pubObj("b", "second")
	same.UpdatedAt = same.UpdatedAt.Add(time.Hour)
	pub.mu.Lock()
	pub.rows = append(pub.rows, pubObj("a", "first, edited"), same)
	pub.mu.Unlock()
	_, err = p.Pull(ctx)
	require.NoError(t, err)

	rows := func(id string) int {
		vs, err := dst.Embeddings().Get(ctx, id, arrivedModel)
		require.NoError(t, err)
		return len(vs)
	}
	assert.Zero(t, rows("a"), "vectors of a text the object no longer holds")
	assert.Equal(t, 1, rows("b"))
}

// A pull into an instance with no embedding model stores as before.
func TestPullWithoutAModelQueuesNothing(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first")}}
	p, dst := newPuller(t, pub, 10)
	n, err := p.Pull(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Empty(t, queued(t, dst))
}

// A push into a stopped instance's database queues what it wrote there, and
// nothing for an object the target held already.
func TestLocalPushQueuesWhatItStoresToBeEmbedded(t *testing.T) {
	ctx := context.Background()
	dst, path := newTestDB(t)
	registerModel(t, dst)
	held := makeObject("held", "h-held")
	require.NoError(t, dst.Objects().Create(ctx, &held))
	require.NoError(t, dst.Close(ctx))

	pusher := NewLocalPusher("test-fed", path, nil, storageutil.NewTestBlobStore(t))
	require.NoError(t, pusher.Push(ctx, []storage.KnowledgeObject{makeObject("new", "h-new"), held}, nil, nil))

	again, err := storageutil.NewDriver("sqlite", path, storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	require.NoError(t, again.Init(ctx))
	t.Cleanup(func() { _ = again.Close(ctx) })
	assert.Equal(t, []string{"new"}, queued(t, again))
}
