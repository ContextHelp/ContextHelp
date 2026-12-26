package projection

import (
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// BodyText returns the object's body under the defaulting rule storage
// applies when it persists an object: TextContent, else RawContent. The
// ref of a blob the server stored for the object (ContentRef) is a
// pointer to content, not text, and is never the body: an object whose
// content is such a ref and that carries no text has none. Text that
// only reads like a ref is text.
func BodyText(ko *storage.KnowledgeObject) string {
	if ko == nil {
		return ""
	}
	for _, s := range []string{ko.TextContent, ko.RawContent} {
		if _, ref := ko.ContentRef(s); s != "" && !ref {
			return s
		}
	}
	return ""
}

// EmbeddingText returns the text ingest embeds for ko: ProjectIndex's
// EmbeddingText (body, summaries, sections) with the body taken from
// BodyText. A pipeline draft has not been through storage's TextContent
// default yet, so it yields the same text before and after persistence.
// ko is not modified.
func EmbeddingText(ko *storage.KnowledgeObject) string {
	if ko == nil {
		return ""
	}
	if ko.TextContent != "" || ko.RawContent == "" {
		return ProjectIndex(ko).EmbeddingText
	}
	defaulted := *ko
	defaulted.TextContent = BodyText(ko)
	return ProjectIndex(&defaulted).EmbeddingText
}
