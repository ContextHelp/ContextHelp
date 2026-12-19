package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

var errGetFailed = errors.New("object read failed")

// getFailObjects fails Get of one id, once armed.
type getFailObjects struct {
	storage.ObjectStore
	id    string
	armed *atomic.Bool
}

func (o getFailObjects) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	if id == o.id && o.armed.Load() {
		return nil, errGetFailed
	}
	return o.ObjectStore.Get(ctx, id)
}

type getFailDriver struct {
	storage.StorageDriver
	objs getFailObjects
}

func (d getFailDriver) Objects() storage.ObjectStore { return d.objs }

func (d getFailDriver) InstanceKeys() storage.InstanceKeyStore {
	return d.StorageDriver.(storage.InstanceKeysProvider).InstanceKeys()
}

// An object read that fails while an erasure collects the pages whose
// notes go with it fails the erasure before anything is deleted: the
// objects and the page's note stay, by source key and by id.
func TestErase_ObjectReadFailureDeletesNothing(t *testing.T) {
	for _, byID := range []bool{false, true} {
		name := map[bool]string{false: "by source key", true: "by id"}[byID]
		t.Run(name, func(t *testing.T) {
			base := storageutil.NewTestDriver(t)
			var armed atomic.Bool
			svc := noteSvc(getFailDriver{StorageDriver: base, objs: getFailObjects{ObjectStore: base.Objects(), id: "rf-1", armed: &armed}}, memKeys(t))
			const page = "https://example.com/read-fails"
			hl := storeHighlight(t, base, nil, page, "rf-1")
			_, err := svc.SetPageNote(ownerCtx(), page, "kept", 0)
			require.NoError(t, err)
			armed.Store(true)
			if byID {
				_, err = svc.EraseObject(ownerCtx(), hl.ID, "test")
			} else {
				_, err = svc.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: hl.SourceKey})
			}
			require.ErrorIs(t, err, errGetFailed)
			armed.Store(false)
			_, gerr := base.Objects().Get(ownerCtx(), hl.ID)
			require.NoError(t, gerr, "nothing deleted")
			require.NotNil(t, noteRow(t, base, page), "the note stays")
		})
	}
}
