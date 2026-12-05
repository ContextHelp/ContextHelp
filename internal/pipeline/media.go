package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// ErrNoMedia means MediaPath was asked for the media of a draft that
// holds none: no stored original and no binary content.
var ErrNoMedia = errors.New("pipeline: draft holds no media")

type blobsCtxKey struct{}

// WithBlobs returns ctx carrying the blob store MediaPath reads stored
// originals from. A run without one (a stateless worker) reads the media
// the draft itself still holds.
func WithBlobs(ctx context.Context, store storage.BlobStore) context.Context {
	if store == nil {
		return ctx
	}
	return context.WithValue(ctx, blobsCtxKey{}, store)
}

// BlobsFromContext returns the blob store attached to ctx via WithBlobs,
// or nil when none is present.
func BlobsFromContext(ctx context.Context) storage.BlobStore {
	store, _ := ctx.Value(blobsCtxKey{}).(storage.BlobStore)
	return store
}

// mediaExt matches a file extension safe to put in a temp file name.
var mediaExt = regexp.MustCompile(`^\.[A-Za-z0-9]{1,10}$`)

// MediaPath is the one way a step reads the media a draft stands for. It
// materializes the draft's original, read from the blob store, into a
// file in a private directory of the run's scratch space (mode 0700, the
// file 0600), and returns the path. The path is valid until the run ends;
// the run removes it on success, failure and panic. The same original is
// written once per run: later calls return the same path.
//
// The file is named after the original's extension, which tools use to
// pick a decoder. draft.Source is only read for that extension and for
// nothing else: it is the human-readable origin and is never opened.
//
// The bytes come from the stored original (ADR-076 §3), checked against
// its SHA-256 key. When the run has no blob store, or the store lacks the
// blob, they come from the draft's own content, if that is still the
// original's bytes. Anything else fails: a step is never handed text a
// previous step extracted as if it were the media.
func MediaPath(ctx context.Context, draft *storage.KnowledgeObject) (string, error) {
	s, ok := ctx.Value(scratchCtxKey{}).(*Scratch)
	if !ok {
		return "", ErrNoScratch
	}
	orig, hasOrig := blob.OriginalOf(draft)
	key := orig.Key
	if !hasOrig {
		if !HoldsBinary(draft) {
			return "", Permanent(ErrNoMedia)
		}
		key = blob.OriginalKey(ContentBytes(draft))
	}
	if p, ok := s.mediaPath(key); ok {
		return p, nil
	}

	dir, err := ScratchDir(ctx, "ctxt-media-*")
	if err != nil {
		return "", fmt.Errorf("media: %w", err)
	}
	path := filepath.Join(dir, "media"+extOf(orig.FileName, draft.Source))
	if err := writeMedia(ctx, path, key, hasOrig, draft); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("media: %w", err)
	}
	s.setMediaPath(key, path)
	return path, nil
}

func (s *Scratch) mediaPath(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.media[key]
	return p, ok
}

func (s *Scratch) setMediaPath(key, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.media == nil {
		s.media = make(map[string]string)
	}
	s.media[key] = path
}

// extOf is the extension of the original's file name, else of source,
// when it is short and alphanumeric; otherwise empty.
func extOf(fileName, source string) string {
	for _, name := range []string{fileName, source} {
		if ext := filepath.Ext(filepath.Base(strings.ReplaceAll(name, `\`, "/"))); mediaExt.MatchString(ext) {
			return strings.ToLower(ext)
		}
	}
	return ""
}

// writeMedia writes the original under key to path.
func writeMedia(ctx context.Context, path, key string, stored bool, draft *storage.KnowledgeObject) (err error) {
	var src io.Reader
	if store, ok := ctx.Value(blobsCtxKey{}).(storage.BlobStore); ok && stored {
		rc, _, gerr := store.Get(ctx, key)
		switch {
		case gerr == nil:
			defer func() { _ = rc.Close() }()
			src = rc
		case !errors.Is(gerr, storage.ErrBlobNotFound):
			return fmt.Errorf("read original %s: %w", key, gerr)
		}
	}
	if src == nil {
		content := ContentBytes(draft)
		if !HoldsBinary(draft) || blob.OriginalKey(content) != key {
			return Permanent(fmt.Errorf("original %s is not in the blob store and the draft no longer holds it", key))
		}
		src = strings.NewReader(content)
	}

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), src); err != nil {
		return fmt.Errorf("write original %s: %w", key, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != key {
		return Permanent(fmt.Errorf("original %s: stored bytes hash to %s", key, got))
	}
	return nil
}
