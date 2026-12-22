package service

import (
	"bytes"
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// switchKeys is a key provider that can be taken down.
type switchKeys struct {
	keys.Provider
	down *atomic.Bool
}

func (k switchKeys) Wrap(ctx context.Context, id string, m, aad []byte) ([]byte, string, error) {
	if k.down.Load() {
		return nil, "", keys.ErrUnavailable
	}
	return k.Provider.Wrap(ctx, id, m, aad)
}

func (k switchKeys) Unwrap(ctx context.Context, id string, w, aad []byte) ([]byte, error) {
	if k.down.Load() {
		return nil, keys.ErrUnavailable
	}
	return k.Provider.Unwrap(ctx, id, w, aad)
}

// afterCreateObjects runs after once, after the first encrypted create.
type afterCreateObjects struct {
	storage.ObjectStore
	after func()
	done  *atomic.Bool
}

func (o afterCreateObjects) Create(ctx context.Context, obj *storage.KnowledgeObject) error {
	if err := o.ObjectStore.Create(ctx, obj); err != nil {
		return err
	}
	if obj.Encrypted && o.done.CompareAndSwap(false, true) {
		o.after()
	}
	return nil
}

type afterCreateDriver struct {
	storage.StorageDriver
	objs afterCreateObjects
}

func (d afterCreateDriver) Objects() storage.ObjectStore { return d.objs }

func (d afterCreateDriver) InstanceKeys() storage.InstanceKeyStore {
	return d.StorageDriver.(storage.InstanceKeysProvider).InstanceKeys()
}

// A raw encrypted capture whose late seal fails (a plain note stored on
// its page between the first seal and the store, the key gone since) is
// stored and everything that follows the store runs: the answer names
// the object, its mention edges are written. The plain note is sealed
// by the owner's next read once the key is back.
func TestAnalyzeRaw_LateSealFailureCompletesCapture(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	kp := memKeys(t)
	var down, done atomic.Bool
	const page = "https://example.com/late-seal"
	storeHighlight(t, base, nil, page, "ls-plain")
	drv := afterCreateDriver{StorageDriver: base, objs: afterCreateObjects{ObjectStore: base.Objects(), done: &done, after: func() {
		_ = base.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "written meanwhile", Version: 1, UpdatedAt: time.Now()}, "")
		down.Store(true)
	}}}
	svc := noteSvc(drv, switchKeys{Provider: kp, down: &down})
	_ = sealedKeyOf(t, svc, page)

	res, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{
		Content: "an encrypted selection", Encrypt: true, Raw: true,
		Source: page, SourceKey: page + storage.SelectionKeyMark + "ls-enc", Mentions: []string{"@person.alice"},
	})
	require.NoError(t, err, "the capture is stored: the answer says so")
	require.NotEmpty(t, res.ObjectID)
	stored, err := base.Objects().Get(ownerCtx(), res.ObjectID)
	require.NoError(t, err)
	assert.True(t, stored.Encrypted)
	edges, err := base.Edges().ListFrom(ownerCtx(), "object", res.ObjectID)
	require.NoError(t, err)
	assert.NotEmpty(t, edges, "the mention edges that follow the store are written")

	down.Store(false)
	assert.Equal(t, "written meanwhile", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
	assert.Nil(t, noteRow(t, base, page), "the owner's read sealed the plain note")
}

// An encrypted inbox capture whose late seal fails is answered stored,
// as the raw path answers it: the object is kept, the inbox event is
// published, and the warning names neither the page nor the error. The
// plain note is sealed by the owner's next read once the key is back.
func TestCaptureToInbox_LateSealFailureCompletesCapture(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	kp := memKeys(t)
	var down, done atomic.Bool
	const page = "https://example.com/late-seal-inbox"
	storeHighlight(t, base, nil, page, "lsi-plain")
	drv := afterCreateDriver{StorageDriver: base, objs: afterCreateObjects{ObjectStore: base.Objects(), done: &done, after: func() {
		_ = base.PageNotes().Put(ownerCtx(), storage.PageNote{Key: page, Note: "written meanwhile", Version: 1, UpdatedAt: time.Now()}, "")
		down.Store(true)
	}}}
	svc := noteSvc(drv, switchKeys{Provider: kp, down: &down})
	_ = sealedKeyOf(t, svc, page)

	var published atomic.Int32
	un := svc.Bus.Subscribe(string(events.TopicInboxCaptured), func(context.Context, kitbus.Event) error {
		published.Add(1)
		return nil
	})
	t.Cleanup(un)
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	obj, err := svc.CaptureToInbox(ownerCtx(), InboxCaptureRequest{Content: "an encrypted inbox note", Source: page, Encrypt: true})
	require.NoError(t, err, "the capture is stored: the answer says so")
	require.NotNil(t, obj)
	require.True(t, done.Load(), "fixture: the late seal ran with the key down")
	stored, err := base.Objects().Get(ownerCtx(), obj.ID)
	require.NoError(t, err)
	assert.True(t, stored.Encrypted)
	assert.Equal(t, inboxStatus, stored.Status)
	assert.EqualValues(t, 1, published.Load(), "the inbox capture is announced")
	assert.Contains(t, logs.String(), obj.ID, "the late seal failure is logged")
	assert.NotContains(t, logs.String(), page, "the warning names no page")
	assert.NotContains(t, logs.String(), keys.ErrUnavailable.Error(), "the warning carries no error text")

	down.Store(false)
	assert.Equal(t, "written meanwhile", pageNoteOf(ownerCtx(), t, svc, page).SetNote)
	assert.Nil(t, noteRow(t, base, page), "the owner's read sealed the plain note")
}
