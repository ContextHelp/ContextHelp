package federation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const notePage = "https://example.com/pulled-page"

// encryptedHighlight is an encrypted highlight of notePage, as a peer
// sends one.
func encryptedHighlight(id string) storage.KnowledgeObject {
	o := pubObj(id, "")
	o.Summaries = nil
	o.Source, o.SourceKey, o.Encrypted = notePage, notePage+storage.SelectionKeyMark+id, true
	o.RawContent = "ctxt:enc:v1:AAAA"
	storage.QuoteAnchor{Exact: "sealed quote " + id}.SetOn(&o.Metadata)
	return o
}

func putPlainNote(t *testing.T, drv storage.StorageDriver, note string) {
	t.Helper()
	require.NoError(t, drv.PageNotes().Put(context.Background(), storage.PageNote{
		Key: notePage, Note: note, Version: 1, UpdatedAt: time.Now().UTC(),
	}, ""))
}

// A pull with the instance's sealer seals the page's plain note before
// it stores the encrypted highlight and again once it is stored; a
// sealer failure (no key) stores nothing.
func TestPullSealsPlainPageNoteOfEncryptedHighlight(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{encryptedHighlight("enc-1")}}
	p, dst := newPuller(t, pub, 10)
	putPlainNote(t, dst, "PULL-PLAIN-NOTE-CANARY")
	var calls [][]string
	stored := func() bool {
		_, err := dst.Objects().Get(context.Background(), "enc-1")
		return err == nil
	}
	p.SetPageNoteSealer(func(_ context.Context, objs []storage.KnowledgeObject) error {
		calls = append(calls, storage.EncryptedCapturePages(objs))
		if len(calls) == 1 {
			assert.False(t, stored(), "the sealer runs before the highlight is stored")
		}
		return nil
	})

	n, err := p.Pull(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	require.Len(t, calls, 2, "before and after the store")
	assert.Contains(t, calls[0], notePage)

	down := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{encryptedHighlight("enc-2")}}
	p2, dst2 := newPuller(t, down, 10)
	keyErr := errors.New("key provider unavailable")
	p2.SetPageNoteSealer(func(context.Context, []storage.KnowledgeObject) error { return keyErr })
	_, err = p2.Pull(context.Background())
	require.ErrorIs(t, err, keyErr)
	assert.Empty(t, storedIDs(t, dst2), "nothing is stored")
}

// A pull with no sealer cannot seal: it refuses an encrypted highlight
// whose page holds a plain note with text, and stores it otherwise.
func TestPullWithoutSealerRefusesEncryptedHighlightOnPlainNote(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{encryptedHighlight("enc-1")}}
	p, dst := newPuller(t, pub, 10)
	putPlainNote(t, dst, "PULL-PLAIN-NOTE-CANARY")

	_, err := p.Pull(context.Background())
	require.ErrorIs(t, err, storage.ErrPlainPageNote)
	assert.NotContains(t, err.Error(), "CANARY")
	assert.Empty(t, storedIDs(t, dst))

	putPlainNote(t, dst, "")
	n, err := p.Pull(context.Background())
	require.NoError(t, err, "a cleared plain row holds no text")
	assert.Equal(t, 1, n)
}

// A local push has no key for the target: an encrypted highlight whose
// page holds a plain note with text at the target is refused, nothing
// of it is stored and the watermark stays; a page with no note takes it.
func TestLocalPusherRefusesEncryptedHighlightOnPlainNote(t *testing.T) {
	target, targetPath := newTestDB(t)
	putPlainNote(t, target, "LOCAL-PLAIN-NOTE-CANARY")
	require.NoError(t, target.Close(context.Background()))
	pusher := NewLocalPusher("test-fed", targetPath, nil, storageutil.NewTestBlobStore(t))

	enc := encryptedHighlight("enc-local")
	enc.ChangeSeq = 7
	err := pusher.Push(context.Background(), []storage.KnowledgeObject{enc}, nil, nil)
	require.ErrorIs(t, err, storage.ErrPlainPageNote)
	assert.NotContains(t, err.Error(), "example.com")
	wm, err := pusher.Watermark(context.Background())
	require.NoError(t, err)
	assert.Zero(t, wm)

	other := encryptedHighlight("enc-other")
	other.Source, other.SourceKey = "https://example.com/no-note", "https://example.com/no-note"+storage.SelectionKeyMark+"enc-other"
	require.NoError(t, pusher.Push(context.Background(), []storage.KnowledgeObject{other}, nil, nil))

	reopened, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	t.Cleanup(func() { _ = reopened.Close(context.Background()) })
	require.NoError(t, reopened.Init(context.Background()))
	_, err = reopened.Objects().Get(context.Background(), "enc-local")
	require.ErrorIs(t, err, storage.ErrNotFound)
	_, err = reopened.Objects().Get(context.Background(), "enc-other")
	require.NoError(t, err)
}
