package storage

import "time"

// ExpiryCursor is a place in ListExpired's order: the expiry time and id
// of the last object read. It stays valid when that object is gone.
type ExpiryCursor struct {
	At time.Time
	ID string
}

// ExpiryCursorOf is the cursor after o, which must have an expiry time.
func ExpiryCursorOf(o *KnowledgeObject) ExpiryCursor {
	if o.ExpiresAt == nil {
		return ExpiryCursor{}
	}
	return ExpiryCursor{At: *o.ExpiresAt, ID: o.ID}
}
