package storageutil

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// DropSealedHash blanks the content hash row holds when row is an
// encrypted object: a hash a federation peer stored for it is the plain
// hash of its plaintext (pushed before hashes of sealed content were
// keyed) or a hash keyed under the peer's own key, meaningless here, and
// a re-push of the object is what tells the receiver to drop it. A
// plaintext row, or one with no hash, is left alone. The blank is
// written to objs only while row is unchanged since it was read
// (storage.ErrObjectChanged otherwise); objs must be a store the row may
// be written through whole (not a restricted viewer's).
func DropSealedHash(ctx context.Context, objs storage.ObjectStore, row *storage.KnowledgeObject) error {
	if row == nil || !row.Encrypted || row.ContentHash == "" {
		return nil
	}
	blanked := *row
	blanked.ContentHash = ""
	if err := objs.UpdateUnchanged(ctx, &blanked, row.ChangeSeq); err != nil {
		return fmt.Errorf("drop content hash of encrypted object %s: %w", row.ID, err)
	}
	return nil
}
