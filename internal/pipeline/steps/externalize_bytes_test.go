package steps

import (
	"context"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Texts that differ only in case or whitespace are different content:
// each gets its own blob, and storing one leaves the other's bytes alone.
func TestExternalizeKeepsCosmeticVariantsApart(t *testing.T) {
	pairs := map[string][2]string{
		"case":        {"The Quick Brown Fox jumps over it", "the quick brown fox jumps over it"},
		"indentation": {"if ok:\n    run()\n    stop()\n", "if ok: run() stop()"},
		"line breaks": {"roses are red,\nviolets are blue,\n", "roses are red, violets are blue,"},
	}
	for _, sealKey := range [][]byte{nil, []byte("0123456789abcdef0123456789abcdef")} {
		ctx := context.Background()
		mode := "plain "
		if sealKey != nil {
			ctx, mode = storageutil.WithSealHashKey(ctx, sealKey), "sealed "
		}
		for name, pair := range pairs {
			t.Run(mode+name, func(t *testing.T) {
				store, err := local.New(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				var keys []string
				for _, text := range pair {
					got, err := NewExternalizer(store, 8).Run(ctx, &storage.KnowledgeObject{RawContent: text, Source: "s"})
					if err != nil {
						t.Fatal(err)
					}
					key, _ := got.Metadata[blob.MetaBlobKey].(string)
					if want := blob.OriginalKeyUnder(sealKey, text); key != want {
						t.Errorf("blob_key = %s, want the key of the exact bytes %s", key, want)
					}
					keys = append(keys, key)
				}
				for i, text := range pair {
					if got := readBlob(t, store, keys[i]); got != text {
						t.Errorf("blob %d = %q, want %q", i, got, text)
					}
				}
			})
		}
	}
}

// Text externalized by an earlier release is keyed by the hash of its
// normalised form and source, which is also the key of the binary made of
// those very bytes. Storing that binary must not replace the text.
func TestBinaryDoesNotOverwriteOlderTextBlob(t *testing.T) {
	const text, source = "Older   Stored Text", "src"
	binary := "older stored text\x00" + source
	for _, sealKey := range [][]byte{nil, []byte("0123456789abcdef0123456789abcdef")} {
		ctx, oldKey := context.Background(), storageutil.ContentHash(text, source)
		if sealKey != nil {
			ctx = storageutil.WithSealHashKey(ctx, sealKey)
			oldKey = storageutil.KeyedContentHash(sealKey, text, source)
		}
		if got := blob.OriginalKeyUnder(sealKey, binary); got != oldKey {
			t.Fatalf("keys differ: %s != %s", got, oldKey)
		}
		store, err := local.New(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Put(ctx, oldKey, strings.NewReader(text), storage.BlobMeta{}); err != nil {
			t.Fatal(err)
		}
		if _, err := NewExternalizer(store, 8).Run(ctx, &storage.KnowledgeObject{RawContent: binary, Source: "s"}); err == nil {
			t.Error("externalize stored the binary over the older text")
		}
		if _, err := blob.PutOriginal(ctx, store, sealKey, binary, "application/octet-stream", "x"); err == nil {
			t.Error("the original was stored over the older text")
		}
		if got := readBlob(t, store, oldKey); got != text {
			t.Errorf("older blob = %q, want %q", got, text)
		}
	}
}

// Putting the same binary again is no conflict.
func TestBinaryPutTwice(t *testing.T) {
	store, err := local.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const binary = "a\x00b"
	for range 2 {
		if _, err := blob.PutOriginal(context.Background(), store, nil, binary, "application/octet-stream", "x"); err != nil {
			t.Fatal(err)
		}
	}
}

func readBlob(t *testing.T, store storage.BlobStore, key string) string {
	t.Helper()
	got, err := blob.Content(context.Background(), store, "blob://"+key)
	if err != nil {
		t.Fatal(err)
	}
	return got
}
