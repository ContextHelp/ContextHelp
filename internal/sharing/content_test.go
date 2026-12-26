package sharing_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/blobtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// countingBlobs counts the bytes read from the blobs.
type countingBlobs struct {
	storage.BlobStore
	read *int
}

func (c countingBlobs) Get(ctx context.Context, key string) (io.ReadCloser, storage.BlobMeta, error) {
	rc, meta, err := c.BlobStore.Get(ctx, key)
	if err != nil {
		return nil, meta, err
	}
	return countingReader{rc, c.read}, meta, nil
}

type countingReader struct {
	io.ReadCloser
	read *int
}

func (r countingReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	*r.read += n
	return n, err
}

type countingDriver struct {
	storage.StorageDriver
	read *int
}

func (d countingDriver) Blobs() storage.BlobStore {
	return countingBlobs{d.StorageDriver.Blobs(), d.read}
}

// A restricted read takes of a stored blob only what it shows: a preview
// (and the look-ahead masking needs) unless the whole content is asked
// for, and nothing for content the view does not show.
func TestScopedContentReadsAreBounded(t *testing.T) {
	const limit, lookahead, size = 100, 4096, 1 << 20
	ctx := context.Background()
	read := 0
	drv := countingDriver{storageutil.NewTestDriver(t), &read}
	key := blobtest.KeyOf("bounded")
	require.NoError(t, drv.StorageDriver.Blobs().Put(ctx, key, strings.NewReader(strings.Repeat("word ", size/5)), storage.BlobMeta{}))
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "big", Type: "note", Status: storage.ObjectStatusActive, RawContent: blobref.For(key),
		BlobKeys: []string{key}, CreatedAt: now, UpdatedAt: now,
	}))

	viewer := func(fields []string, mask []string) sharing.Viewer {
		v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_bounded", Grants: []sharing.Grant{{ID: "g", Audience: "a", Policy: sharing.Policy{
			Name: "bounded", Data: "type==note", Fields: map[string][]string{"*": fields}, Redact: sharing.Redact{Mask: mask},
		}}}})
		require.NoError(t, err)
		return v
	}
	all := []string{sharing.FieldAll}
	for name, tc := range map[string]struct {
		viewer sharing.Viewer
		whole  bool
		bytes  int // bytes read at most
		shown  int // bytes of content shown at most
	}{
		"preview":        {viewer(all, nil), false, limit + 1, limit},
		"masked preview": {viewer(all, []string{"email"}), false, limit + lookahead + 1, limit},
		"whole":          {viewer(all, []string{"email"}), true, size, size},
		"not shown":      {viewer([]string{sharing.FieldTitle}, nil), true, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			read = 0
			rctx := scopedCtx(tc.viewer)
			if tc.whole {
				rctx = sharing.WithWholeContent(rctx)
			}
			o, err := sharing.Scoped(rctx, drv, nil, sharing.WithPreviewBytes(limit)).Objects().Get(rctx, "big")
			require.NoError(t, err)
			assert.LessOrEqual(t, read, tc.bytes)
			assert.LessOrEqual(t, len(o.RawContent), tc.shown)
			assert.Equal(t, tc.shown > 0, o.RawContent != "")
			assert.NotContains(t, o.RawContent, blobref.Prefix)
		})
	}
}
