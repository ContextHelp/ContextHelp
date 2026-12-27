package service

import (
	"context"
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// A selective expiry that changes text taken from a captured file (the
// content or a summary) also deletes that file, the object's original: it
// holds what was redacted and cannot be redacted itself. A match in the
// inbox note or the metadata alone, written beside the capture, keeps it.

// originalKeysOf are the blobs the server stored as obj's original: the
// one metadata names, and the one on its artifact node, which alone names
// it once the metadata has been redacted.
func originalKeysOf(obj *storage.KnowledgeObject) []string {
	var keys []string
	add := func(key string) {
		if obj.OwnsBlob(key) && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	key, _ := obj.Metadata[storage.OriginalBlobKeyMeta].(string)
	add(key)
	if obj.Graph != nil {
		// Not NewNodeID, which panics on ids a row may hold.
		if n := obj.Graph.FindNode(obj.ID + "/" + storage.NodeTypeArtifact + "/0"); n != nil {
			key, _ = n.Metadata[storage.ArtifactMetaBlobKey].(string)
			add(key)
		}
	}
	return keys
}

// dropOriginals removes row's references to its original and reports how
// many originals that deletes. A file that is still the content, byte for
// byte, stays: nothing of it was redacted.
func dropOriginals(row *storage.KnowledgeObject, originals []string) int {
	for _, content := range []string{row.RawContent, row.TextContent} {
		key, ok := row.ContentRef(content)
		if !ok && content != "" {
			key = blob.OriginalKey(content) // content held inline
		}
		if slices.Contains(originals, key) {
			return 0
		}
	}
	if len(originals) > 0 {
		*row = blob.WithoutOriginal(*row)
	}
	return len(originals)
}

// originalDeletionWarning is what whoever schedules a selective expiry is
// told before it happens.
const originalDeletionWarning = "this object keeps its original file: a redaction that changes the content " +
	"or a summary also deletes that file, and this cannot be undone"

// ExpiryScopeWarning is what to tell whoever sets scope on object id: ""
// unless the object keeps a captured file that the scope can delete.
func (s *Service) ExpiryScopeWarning(ctx context.Context, id, scope string) string {
	plan := expiry.ClassifyScope(scope)
	if !plan.RawContent && !plan.NeedsLLM && len(plan.Patterns) == 0 {
		return "" // the whole object (no scope), or only its note or metadata
	}
	obj, err := s.Store(ctx).Objects().Get(ctx, id)
	if err != nil || len(originalKeysOf(obj)) == 0 {
		return ""
	}
	return originalDeletionWarning
}
