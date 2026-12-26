package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// ErrKeyHeld is returned by Put when the key of the content already
// holds other content, which the put would replace.
var ErrKeyHeld = errors.New("blob key holds other content")

// Put stores content under key, its exact-bytes key (OriginalKeyUnder).
//
// Text externalized by an earlier release is stored under the hash of its
// normalised form and source instead. That form is also content, the only
// content that can name such a blob's key, and it holds a NUL byte: for
// content that does, a key holding text is refused, not replaced.
func Put(ctx context.Context, store storage.BlobStore, key, content string, meta storage.BlobMeta) error {
	if strings.IndexByte(content, 0) >= 0 {
		if err := refuseOverText(ctx, store, key, content); err != nil {
			return err
		}
	}
	return store.Put(ctx, key, strings.NewReader(content), meta)
}

func refuseOverText(ctx context.Context, store storage.BlobStore, key, content string) error {
	have, err := store.Exists(ctx, key)
	if err != nil {
		return fmt.Errorf("blob %s: check before write: %w", key, err)
	}
	if !have {
		return nil
	}
	rc, _, err := store.Get(ctx, key)
	if errors.Is(err, storage.ErrBlobNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("blob %s: read before write: %w", key, err)
	}
	defer rc.Close()
	held, err := io.ReadAll(rc)
	if err != nil {
		return fmt.Errorf("blob %s: read before write: %w", key, err)
	}
	if string(held) != content && !blobref.NeedsBlob(string(held)) {
		return fmt.Errorf("blob %s: %w", key, ErrKeyHeld)
	}
	return nil
}
