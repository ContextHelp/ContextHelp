package storagetest

import (
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/blobtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blobref"
)

// bk is the blob key a fixture names name: keys are content hashes
// (storage.CheckBlobKey), so a fixture stores its blob under name's.
func bk(name string) string { return blobtest.KeyOf(name) }

// serverStored records the keys obj names as blobs the server stored for
// it, as externalize_content and AttachOriginal do for the rows they
// write: a key a row only names refers to no blob.
func serverStored(obj *storage.KnowledgeObject) *storage.KnowledgeObject {
	for _, content := range []string{obj.RawContent, obj.TextContent} {
		if key, ok := blobref.Key(content); ok {
			obj.RecordBlobKey(key)
		}
	}
	for _, name := range []string{storage.ArtifactMetaBlobKey, storage.OriginalBlobKeyMeta} {
		key, _ := obj.Metadata[name].(string)
		obj.RecordBlobKey(key)
	}
	return obj
}
