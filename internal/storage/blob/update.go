package blob

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// UpdateObject writes obj over its stored row, then deletes each blob
// the row referred to that obj does not and no other object does: the
// content an update replaced (keys are content hashes, so new content
// gets a new key). A blob younger than DefaultSweepGrace is left to
// Sweep, as DeleteObject leaves it.
//
// Same order as DeleteObject: the row goes first, so a failure after it
// leaves at worst an orphan blob, returned in orphans with the row
// updated and err nil. err reports that the object could not be read or
// updated, nothing changed then; or that a blob obj refers to was
// deleted by a concurrent delete and could not be put back from
// obj.BlobContent (see Ensure), the row updated then.
func UpdateObject(ctx context.Context, drv storage.StorageDriver, obj *storage.KnowledgeObject) (orphans []Orphan, err error) {
	return updateObject(ctx, drv, obj, nil)
}

// UpdateObjectUnchanged is UpdateObject through
// storage.ObjectStore.UpdateUnchanged: the row is written only while its
// change_seq is still changeSeq, else storage.ErrObjectChanged and
// nothing changes.
func UpdateObjectUnchanged(ctx context.Context, drv storage.StorageDriver, obj *storage.KnowledgeObject, changeSeq int64) (orphans []Orphan, err error) {
	return updateObject(ctx, drv, obj, &changeSeq)
}

func updateObject(ctx context.Context, drv storage.StorageDriver, obj *storage.KnowledgeObject, changeSeq *int64) (orphans []Orphan, err error) {
	if holds := drv.Holds(); holds != nil {
		held, herr := holds.IsHeld(ctx, obj.ID)
		if herr != nil && !errors.Is(herr, storage.ErrRestrictedViewer) {
			return nil, fmt.Errorf("update object %s: check hold: %w", obj.ID, herr)
		}
		if held {
			return nil, fmt.Errorf("update object %s: %w", obj.ID, storage.ErrObjectHeld)
		}
	}
	old, err := drv.Objects().Get(ctx, obj.ID)
	if err != nil {
		return nil, fmt.Errorf("update object %s: %w", obj.ID, err)
	}
	if changeSeq != nil {
		err = drv.Objects().UpdateUnchanged(ctx, obj, *changeSeq)
	} else {
		err = drv.Objects().Update(ctx, obj)
	}
	if err != nil {
		return nil, err
	}
	if err := Ensure(ctx, drv.Blobs(), obj); err != nil {
		return nil, fmt.Errorf("update object %s: %w", obj.ID, err)
	}
	kept := Keys(obj)
	for _, key := range Keys(old) {
		if slices.Contains(kept, key) {
			continue
		}
		if err := deleteUnreferenced(ctx, drv, key, false); err != nil {
			orphans = append(orphans, Orphan{Key: key, Err: err})
		}
	}
	return orphans, nil
}
