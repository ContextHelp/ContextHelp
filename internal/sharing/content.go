package sharing

import (
	"context"
	"log/slog"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/pii"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// Content kept outside the row (a blob ref, with or without a prefix of
// it inline) is read here, before Render, so that masking sees it whole
// and nothing after the render has to put content back. A restricted
// viewer's object therefore never holds a blob ref of the server's.
//
// A read of one object asked for with WithWholeContent reads the whole
// blob. Every other read reads a preview: at most the preview limit,
// plus maskLookahead under a masking policy, masked first and cut
// afterwards.

// Metadata the render adds to say what it did with the content.
const (
	// MetaContentTruncated flags an object whose content is a preview.
	MetaContentTruncated = "content_truncated"
	// MetaContentWithheld says why an object that has content shows
	// none: ContentUnavailable.
	MetaContentWithheld = "content_withheld"
	// ContentUnavailable is a stored blob that could not be read.
	ContentUnavailable = "unavailable"
)

// binaryCategory names the marker that stands for content a masking
// policy cannot be applied to: "[binary]", in the style of the masked
// values.
const binaryCategory = "binary"

// DefaultPreviewBytes is the preview limit when none is set
// (WithPreviewBytes).
const DefaultPreviewBytes = 65536

// maskLookahead is how far past the preview limit a masked preview
// reads, so that a value starting before the cut is detected whole. It
// is well past the longest email address, phone number or IP address.
const maskLookahead = 4096

type contentModeKey struct{}

type contentMode int

const (
	contentPreview contentMode = iota
	contentWhole
	contentNone
)

// WithWholeContent makes the object reads of a restricted viewer under
// ctx read stored content whole, as a read of one object answers it.
func WithWholeContent(ctx context.Context) context.Context {
	return context.WithValue(ctx, contentModeKey{}, contentWhole)
}

// withoutContent makes the reads under ctx read no blob: the object is
// released, not returned.
func withoutContent(ctx context.Context) context.Context {
	return context.WithValue(ctx, contentModeKey{}, contentNone)
}

func contentModeOf(ctx context.Context) contentMode {
	m, _ := ctx.Value(contentModeKey{}).(contentMode)
	return m
}

// stored is the outcome of loading an object's content.
type stored struct {
	// obj is the object to render: the given one, or a copy carrying
	// the loaded content in place of its ref.
	obj         *storage.KnowledgeObject
	cut         bool
	unavailable bool
}

// storedRefs is what of an object's content is kept outside its row.
type storedRefs struct {
	raw, text bool
	// prefix reports that TextContent is a prefix of the content.
	prefix bool
}

func refsOf(obj *storage.KnowledgeObject) storedRefs {
	_, raw := obj.ContentRef(obj.RawContent)
	_, text := obj.ContentRef(obj.TextContent)
	prefix, _ := obj.Metadata[blobref.MetaTextTruncated].(bool)
	return storedRefs{raw: raw, text: text, prefix: prefix}
}

// showsContent reports whether obj's view under plan carries its stored
// content at all; a structured type is rebuilt from its fields.
func showsContent(obj *storage.KnowledgeObject, plan RenderPlan) bool {
	_, structured := structuredRenderers[obj.Type]
	return !structured && newFieldSet(plan.FieldsFor(obj.Type)).has(FieldContent)
}

// load reads the content of obj that its view under plan shows. Content
// the view does not show is left as stored: Render copies none of it.
func (d renderDriver) load(ctx context.Context, obj *storage.KnowledgeObject, plan RenderPlan) stored {
	mode := contentModeOf(ctx)
	if mode == contentNone || !showsContent(obj, plan) {
		return stored{obj: obj}
	}
	masked := len(plan.Masked) > 0
	out := stored{obj: obj}
	if refs := refsOf(obj); refs.raw || refs.text {
		var err error
		if out.obj, out.cut, err = d.read(ctx, obj, refs, mode == contentWhole, masked); err != nil {
			// Fail closed, and keep the error to ourselves: it names
			// the blob key.
			slog.Warn("sharing: stored content unavailable", "object", obj.ID)
			cp := *obj
			cp.RawContent, cp.TextContent = "", ""
			return stored{obj: &cp, unavailable: true}
		}
	}
	if masked {
		out.obj = withholdBinary(out.obj)
	}
	return out
}

// read returns a copy of obj with its stored content in place of its
// refs, and whether the content was cut to a preview.
func (d renderDriver) read(ctx context.Context, obj *storage.KnowledgeObject, refs storedRefs, whole, masked bool) (*storage.KnowledgeObject, bool, error) {
	cp := *obj
	field := obj.RawContent
	if !refs.raw {
		field = obj.TextContent
	}
	content, cut, err := d.content(ctx, field, whole, masked)
	if err != nil {
		return nil, false, err
	}
	if refs.raw {
		cp.RawContent = content
	}
	// The text is the content when it is its ref, or a prefix of it, or
	// (on a whole read) when there is none: the default storage applies
	// to inline content. Text kept apart from the content stays.
	if refs.text || refs.prefix || (whole && cp.TextContent == "") {
		cp.TextContent = content
	}
	return &cp, cut, nil
}

// content reads the blob field refers to, whole or as a preview.
func (d renderDriver) content(ctx context.Context, field string, whole, masked bool) (string, bool, error) {
	if whole {
		got, err := blob.Content(ctx, d.blobs, field)
		return got, false, err
	}
	if !masked {
		return blob.Preview(ctx, d.blobs, field, d.preview)
	}
	window, more, err := blob.Preview(ctx, d.blobs, field, d.preview+maskLookahead)
	if err != nil || (!more && int64(len(window)) <= d.preview) {
		return window, false, err
	}
	if blobref.NeedsBlob(window) {
		return window, true, nil // withheld whole (withholdBinary)
	}
	return window[:safeCut(window, int(d.preview))], true, nil
}

// withholdBinary replaces content that cannot be masked with its marker.
// Text kept apart from binary content is text and is masked as usual.
func withholdBinary(obj *storage.KnowledgeObject) *storage.KnowledgeObject {
	raw, text := blobref.NeedsBlob(obj.RawContent), blobref.NeedsBlob(obj.TextContent)
	if !raw && !text {
		return obj
	}
	cp := *obj
	if raw {
		cp.RawContent = pii.Token(binaryCategory)
		if cp.TextContent == obj.RawContent {
			cp.TextContent = ""
		}
	}
	if text {
		cp.TextContent = ""
	}
	return &cp
}

// safeCut returns where to cut window, at most at limit, so that no
// value is split: outside every detected value, and between bytes that
// cannot belong to one, which also keeps out a value the window holds
// only the start of.
func safeCut(window string, limit int) int {
	spans := pii.Spans(window)
	cut := min(limit, len(window))
	for {
		for cut > 0 && !boundary(window, cut) {
			cut--
		}
		moved := false
		for _, s := range spans {
			if s.Start < cut && cut < s.End {
				cut, moved = s.Start, true
			}
		}
		if !moved {
			return cut
		}
	}
}

// valueBytes are the bytes besides letters and digits that an email
// address, phone number or IP address holds without a space.
const valueBytes = "!#$%&'*+-/=?^_`{|}~.@:()[]"

// boundary reports whether s may be cut before byte i.
func boundary(s string, i int) bool {
	if i < len(s) && !utf8.RuneStart(s[i]) {
		return false
	}
	c := s[i-1]
	alnum := c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	return !alnum && strings.IndexByte(valueBytes, c) < 0
}

// withoutStorageNames drops what names the blobs behind a rendered
// object: the keys in its metadata and on its artifact nodes, and the
// flag on its stored prefix.
func withoutStorageNames(out *storage.KnowledgeObject) {
	if out.Metadata != nil {
		m := maps.Clone(out.Metadata)
		delete(m, storage.ArtifactMetaBlobKey)
		delete(m, storage.OriginalBlobKeyMeta)
		delete(m, blobref.MetaTextTruncated)
		out.Metadata = m
	}
	if out.Graph == nil {
		return
	}
	// The graph is the renderer's own copy, its node metadata cloned.
	for _, n := range out.Graph.Nodes {
		if n.NodeType == storage.NodeTypeArtifact {
			delete(n.Metadata, storage.ArtifactMetaBlobKey)
			delete(n.Metadata, storage.ArtifactMetaSHA256) // the blob's address too
		}
	}
}

// markContent records on out what the load did with the content.
func markContent(out *storage.KnowledgeObject, s stored) {
	if !s.cut && !s.unavailable {
		return
	}
	m := maps.Clone(out.Metadata)
	if m == nil {
		m = map[string]any{}
	}
	if s.cut {
		m[MetaContentTruncated] = true
	}
	if s.unavailable {
		m[MetaContentWithheld] = ContentUnavailable
	}
	out.Metadata = m
}
