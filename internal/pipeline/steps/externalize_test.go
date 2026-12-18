package steps

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestExternalizeUnderThreshold(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	step := NewExternalizer(bs, 1024)

	draft := &storage.KnowledgeObject{
		RawContent: "short content",
		Source:     "test",
	}

	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.RawContent != "short content" {
		t.Errorf("content should be unchanged, got %q", got.RawContent)
	}
}

func TestExternalizeOverThreshold(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	step := NewExternalizer(bs, 10) // low threshold for testing

	bigContent := strings.Repeat("x", 100)
	draft := &storage.KnowledgeObject{
		RawContent:  bigContent,
		ContentType: "text/plain",
		Source:      "test",
	}

	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if !blob.IsBlobRef(got.RawContent) {
		t.Fatalf("expected blob:// reference, got %q", got.RawContent)
	}

	// Verify metadata was set.
	if got.Metadata["blob_key"] == nil {
		t.Error("expected blob_key in metadata")
	}
	if got.Metadata["blob_original_size"] == nil {
		t.Error("expected blob_original_size in metadata")
	}

	// Verify content is retrievable from blob store.
	key, _ := blob.BlobKey(got.RawContent)
	rc, _, err := bs.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("get blob: %v", err)
	}
	defer rc.Close()
	retrieved, _ := io.ReadAll(rc)
	if !bytes.Equal(retrieved, []byte(bigContent)) {
		t.Errorf("retrieved content mismatch: got %d bytes, want %d", len(retrieved), len(bigContent))
	}
}

func TestExternalizeExactThreshold(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	step := NewExternalizer(bs, 10)

	// Exactly at threshold — should stay inline.
	draft := &storage.KnowledgeObject{
		RawContent: strings.Repeat("x", 10),
		Source:     "test",
	}

	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if blob.IsBlobRef(got.RawContent) {
		t.Error("content at threshold should stay inline")
	}
}

func TestExternalizeZeroThreshold(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	step := NewExternalizer(bs, 0) // 0 = never externalize

	draft := &storage.KnowledgeObject{
		RawContent: strings.Repeat("x", 1000),
		Source:     "test",
	}

	got, err := step.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if blob.IsBlobRef(got.RawContent) {
		t.Error("threshold 0 should never externalize")
	}
}

func TestExternalizeContract(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	step := NewExternalizer(bs, 1024)

	c := step.Contract()
	if len(c.Requires) == 0 || c.Requires[0] != "RawContent" {
		t.Errorf("requires: got %v, want [RawContent]", c.Requires)
	}
	found := false
	for _, cap := range c.Capabilities {
		if cap == "blob-externalize" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected blob-externalize capability, got %v", c.Capabilities)
	}
}

func TestExternalizeName(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	step := NewExternalizer(bs, 1024)
	if step.Name() != "externalize_content" {
		t.Errorf("name: got %q, want %q", step.Name(), "externalize_content")
	}
}

// The externalized object keeps text to index: a prefix of the content
// when the text is the content, flagged; text set apart is left alone.
func TestExternalizeKeepsTextNotRef(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	content := "quokka marmalade " + strings.Repeat("é", 50) // multi-byte runes past the cap
	cases := map[string]struct {
		text, want string
		flagged    bool
	}{
		"empty text":     {text: "", want: TextPrefix(content, 20), flagged: true},
		"text is raw":    {text: content, want: TextPrefix(content, 20), flagged: true},
		"text set apart": {text: "extracted text", want: "extracted text"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := NewExternalizer(bs, 20).Run(context.Background(), &storage.KnowledgeObject{
				RawContent: content, TextContent: tc.text, Source: "test",
			})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if !blob.IsBlobRef(got.RawContent) {
				t.Fatalf("content not externalized: %q", got.RawContent)
			}
			if got.TextContent != tc.want {
				t.Errorf("TextContent = %q, want %q", got.TextContent, tc.want)
			}
			if flagged, _ := got.Metadata[MetaTextTruncated].(bool); flagged != tc.flagged {
				t.Errorf("%s = %v, want %v", MetaTextTruncated, flagged, tc.flagged)
			}
		})
	}
}

func TestTextPrefixCutsAtRuneBoundary(t *testing.T) {
	s := "ab" + "é" + "cd" // é is 2 bytes: a cap of 3 splits it
	if got := TextPrefix(s, 3); got != "ab" {
		t.Errorf("TextPrefix(3) = %q, want %q", got, "ab")
	}
	if got := TextPrefix(s, 4); got != "abé" {
		t.Errorf("TextPrefix(4) = %q, want %q", got, "abé")
	}
	if got := TextPrefix(s, 0); got != s {
		t.Errorf("TextPrefix(0) = %q, want the whole string", got)
	}
}

// Binary content (not valid UTF-8, or holding NUL) goes to the blob store
// at any size and with the threshold off: a TEXT column cannot hold it.
func TestExternalizeBinaryAtAnySize(t *testing.T) {
	bin := "\x89PNG\x00\xff\xfe"
	for name, run := range map[string]func(bs storage.BlobStore, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error){
		"step over a large threshold": func(bs storage.BlobStore, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
			return NewExternalizer(bs, 1<<20).Run(context.Background(), d)
		},
		"step with threshold off": func(bs storage.BlobStore, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
			return NewExternalizer(bs, 0).Run(context.Background(), d)
		},
		"ExternalizeBinary": func(bs storage.BlobStore, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
			return ExternalizeBinary(context.Background(), bs, d)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bs, _ := local.New(t.TempDir())
			got, err := run(bs, &storage.KnowledgeObject{RawContent: bin, TextContent: bin, Source: "s"})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			if !blob.IsBlobRef(got.RawContent) {
				t.Fatalf("RawContent = %q, want a blob ref", got.RawContent)
			}
			if got.TextContent != "" {
				t.Errorf("TextContent = %q, want empty for binary", got.TextContent)
			}
			s, err := blob.Content(context.Background(), bs, got.RawContent)
			if err != nil || s != bin {
				t.Fatalf("blob = %q, %v; want the exact bytes", s, err)
			}
		})
	}
}

func TestExternalizeBinaryLeavesTextAlone(t *testing.T) {
	bs, _ := local.New(t.TempDir())
	d := &storage.KnowledgeObject{RawContent: "plain héllo", Source: "s"}
	got, err := ExternalizeBinary(context.Background(), bs, d)
	if err != nil || got.RawContent != "plain héllo" {
		t.Fatalf("got %q, %v; want text unchanged", got.RawContent, err)
	}
	// NUL alone is enough: Postgres refuses it in TEXT.
	got, err = ExternalizeBinary(context.Background(), bs, &storage.KnowledgeObject{RawContent: "a\x00b", Source: "s"})
	if err != nil || !blob.IsBlobRef(got.RawContent) {
		t.Fatalf("NUL content: got %q, %v; want a blob ref", got.RawContent, err)
	}
}

// Binary content of a capture to be sealed is never keyed by a plain
// hash: its blob key (and the ref and metadata naming it) is the keyed
// hash of its exact bytes, which tells nothing to whoever lacks the
// content hash key.
func TestExternalizeBinarySealedIsKeyed(t *testing.T) {
	bin := "\x89PNG\x00\xff\xfe"
	hashKey := []byte("0123456789abcdef0123456789abcdef")
	ctx := storageutil.WithSealHashKey(context.Background(), hashKey)
	bs, _ := local.New(t.TempDir())
	got, err := ExternalizeBinary(ctx, bs, &storage.KnowledgeObject{RawContent: bin, Source: "s"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	plain := blob.OriginalKey(bin)
	key, _ := got.Metadata[blob.MetaBlobKey].(string)
	if key == plain || strings.Contains(got.RawContent, plain) {
		t.Fatalf("blob key %q / ref %q is the plain SHA-256 of the content", key, got.RawContent)
	}
	if want := blob.SealedOriginalKey(hashKey, bin); key != want {
		t.Fatalf("blob key = %q, want the keyed hash %q", key, want)
	}
	if _, ok := got.BlobContent[plain]; ok {
		t.Fatal("content kept under the plain hash")
	}
	s, err := blob.Content(context.Background(), bs, got.RawContent)
	if err != nil || s != bin {
		t.Fatalf("blob = %q, %v; want the exact bytes", s, err)
	}
}
