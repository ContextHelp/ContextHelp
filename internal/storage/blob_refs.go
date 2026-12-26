package storage

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// A blob reference is honored only when the server made it. Content,
// metadata and graph are all a caller's to write, so none of them proves
// that: the proof is BlobKeys, which only the code that stores a blob
// sets, no wire format carries, and each driver keeps in its own column.
// Text that merely reads like a ref is plain text.

// OriginalBlobKeyMeta is the object metadata key naming the blob of a
// capture's original.
const OriginalBlobKeyMeta = "original_blob_key"

// ExpiryRedactedAtMeta is the object metadata key an expiry redaction
// stamps with its time.
const ExpiryRedactedAtMeta = "expiry_redacted_at"

// ExpiryRedactedScopeMeta is the object metadata key an expiry redaction
// stamps with what it redacted.
const ExpiryRedactedScopeMeta = "expiry_redacted_scope"

// OwnsBlob reports whether the server stored the blob key for o.
func (o *KnowledgeObject) OwnsBlob(key string) bool {
	return o != nil && key != "" && slices.Contains(o.BlobKeys, key)
}

// RecordBlobKey records that the server stored the blob key for o. Only
// code that has just put the blob may call it.
func (o *KnowledgeObject) RecordBlobKey(key string) {
	if key != "" && !o.OwnsBlob(key) {
		o.BlobKeys = append(slices.Clip(o.BlobKeys), key)
	}
}

// ContentRef returns the key content refers to when content is the ref
// of a blob the server stored for o. Any other content, ref-shaped or
// not, is the content itself.
func (o *KnowledgeObject) ContentRef(content string) (string, bool) {
	key, ok := blobref.Key(content)
	if !ok || !o.OwnsBlob(key) {
		return "", false
	}
	return key, true
}

// namedBlobKeys returns every key o's row names, whoever wrote it, each
// once: its content and text refs, metadata.blob_key, the original's key
// and the blob_key of its artifact nodes.
func namedBlobKeys(o *KnowledgeObject) []string {
	var keys []string
	add := func(key string) {
		if key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, content := range []string{o.RawContent, o.TextContent} {
		key, _ := blobref.Key(content)
		add(key)
	}
	for _, m := range []string{ArtifactMetaBlobKey, OriginalBlobKeyMeta} {
		key, _ := o.Metadata[m].(string)
		add(key)
	}
	if o.Graph != nil {
		for _, n := range o.Graph.Nodes {
			if n.NodeType == NodeTypeArtifact {
				key, _ := n.Metadata[ArtifactMetaBlobKey].(string)
				add(key)
			}
		}
	}
	return keys
}

// ServerBlobKeys returns the keys a driver records for o's row: those o
// names and the server stored, either now (o.BlobKeys) or before (stored,
// the row's recorded keys). A caller that writes back an object it built
// itself keeps the row's blobs; naming any other key records nothing.
func ServerBlobKeys(o *KnowledgeObject, stored []string) []string {
	var keys []string
	for _, key := range namedBlobKeys(o) {
		if o.OwnsBlob(key) || slices.Contains(stored, key) {
			keys = append(keys, key)
		}
	}
	return keys
}

// LegacyBlobKeys returns the keys of a row whose blob_keys column is
// NULL: written before drivers recorded them, or since by a binary that
// does not. The server wrote a content ref together with the same
// metadata.blob_key, and an original's key together with the same key on
// an artifact node; a key named one way only is a caller's text, with
// the exceptions the server itself wrote:
//
//   - a sealed capture's ref is inside its sealed content, so
//     metadata.blob_key stands alone;
//   - an expiry redaction of the text kept metadata.blob_key, naming the
//     content as it was, beside the redacted text;
//   - an expiry redaction of the metadata dropped blob_key and kept the
//     ref, and dropped original_blob_key and kept the original's node.
//
// Nothing in such a row tells a pair a caller wrote from one the server
// did. Drivers' reference counts follow the same rules in SQL.
func LegacyBlobKeys(o *KnowledgeObject) []string {
	var keys []string
	add := func(key string) {
		if key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	key, _ := o.Metadata[ArtifactMetaBlobKey].(string)
	ref := blobref.For(key)
	redacted := expiryRedacted(o)
	if o.Encrypted || redacted || o.RawContent == ref || o.TextContent == ref {
		add(key)
	}
	if redacted && key == "" {
		for _, content := range []string{o.RawContent, o.TextContent} {
			k, _ := blobref.Key(content)
			add(k)
		}
	}
	add(legacyOriginalKey(o))
	return keys
}

// expiryRedacted reports whether an expiry redaction stamped o: its time
// and its scope, which every redaction wrote together.
func expiryRedacted(o *KnowledgeObject) bool {
	at, _ := o.Metadata[ExpiryRedactedAtMeta].(string)
	scope, _ := o.Metadata[ExpiryRedactedScopeMeta].(string)
	return at != "" && scope != ""
}

// legacyOriginalKey is the key of o's original, "" without one:
// metadata.original_blob_key when an artifact node names it too. An
// expiry redaction of the metadata dropped that key and left the graph,
// so the original's own node names it alone.
func legacyOriginalKey(o *KnowledgeObject) string {
	orig, _ := o.Metadata[OriginalBlobKeyMeta].(string)
	if o.Graph == nil {
		return ""
	}
	ownNode := ""
	if orig == "" {
		if !expiryRedacted(o) {
			return ""
		}
		ownNode = o.ID + originalNodeSuffix
	}
	for _, n := range o.Graph.Nodes {
		if n.NodeType != NodeTypeArtifact {
			continue
		}
		k, _ := n.Metadata[ArtifactMetaBlobKey].(string)
		if (orig != "" && k == orig) || (orig == "" && n.ID == ownNode) {
			return k
		}
	}
	return ""
}

// originalNodeSuffix is what follows an object's id in the id of its
// original's artifact node: NewNodeID(id, NodeTypeArtifact, 0), which
// panics on the ids a row may hold.
const originalNodeSuffix = "/" + NodeTypeArtifact + "/0"

// blobKeysColumn is the blob_keys column of an object row. Write differs
// on every write of the column: a write of content or metadata that
// leaves the column as it was is one by a binary that does not know it,
// and the drivers' triggers then set it NULL.
type blobKeysColumn struct {
	Keys  []string `json:"k"`
	Write string   `json:"w"`
}

// BlobKeysWrite is a new value for the column's write mark, for the
// statements that rewrite content or metadata without the keys.
func BlobKeysWrite() string { return uuid.NewString() }

// BlobKeysColumn is the value a driver stores in an object row's
// blob_keys column. NULL marks a row whose keys are not recorded
// (LegacyBlobKeys).
func BlobKeysColumn(keys []string) string {
	if keys == nil {
		keys = []string{}
	}
	b, _ := json.Marshal(blobKeysColumn{Keys: keys, Write: BlobKeysWrite()}) // strings always encode
	return string(b)
}

// LoadBlobKeys sets o.BlobKeys from its row's blob_keys column, nil for
// NULL: the keys are then derived from the row (LegacyBlobKeys), which
// must be decoded into o already.
func LoadBlobKeys(o *KnowledgeObject, column []byte) error {
	if column == nil {
		o.BlobKeys = LegacyBlobKeys(o)
		return nil
	}
	var c blobKeysColumn
	if err := json.Unmarshal(column, &c); err != nil {
		return fmt.Errorf("unmarshal blob_keys: %w", err)
	}
	if len(c.Keys) > 0 {
		o.BlobKeys = c.Keys
	}
	return nil
}
