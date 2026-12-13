// Package taxonomy centralises KnowledgeObject Type and Subtype string constants.
// Use these instead of inline literals to prevent typos and ease future refactors.
package taxonomy

// Object types — values for KnowledgeObject.Type.
const (
	TypeURL      = "url"
	TypeText     = "text"
	TypeImage    = "image"
	TypeAudio    = "audio"
	TypeVideo    = "video"
	TypeFeed     = "feed"
	TypeDocument = "document"
	TypeCode     = "code"
	// TypeList is a list object: the list or grid page items were
	// captured from (one per list URL and query), linked to each item.
	TypeList = "list"
)
