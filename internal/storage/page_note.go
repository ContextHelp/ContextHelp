package storage

import (
	"context"
	"time"
)

// PageNote is the note on one page's highlights, the owner's: one row
// per page key. A plain note is keyed by the page's canonical URL and
// holds its text. A sealed note (the page has an encrypted capture)
// is keyed by a keyed hash of the URL and holds sealed text: the row
// names neither the page nor the note to a reader of the database.
type PageNote struct {
	// Key is the page key: the canonical URL, or for a sealed note
	// PageNoteSealedKeyPrefix and the keyed hash.
	Key string
	// Note is the note's text, or the sealed text when Sealed.
	Note string
	// Sealed says Note is sealed and Key a keyed hash.
	Sealed    bool
	UpdatedAt time.Time
}

// PageNoteSealedKeyPrefix starts the key of a sealed page note; a
// canonical URL never starts with it.
const PageNoteSealedKeyPrefix = "hmac:"

// PageNoteStore keeps the page notes. It is an owner-only store: a
// restricted or nil viewer's scoped driver refuses every method with
// ErrRestrictedViewer.
type PageNoteStore interface {
	// Get returns the note stored under key; ErrNotFound when none is.
	Get(ctx context.Context, key string) (*PageNote, error)
	// Put stores n under n.Key, replacing the note stored there, and
	// in the same transaction removes the note stored under drop when
	// drop is not "" and not n.Key: a page holds one note however it is
	// keyed.
	Put(ctx context.Context, n PageNote, drop string) error
	// Delete removes the note stored under key; no note there is no
	// error.
	Delete(ctx context.Context, key string) error
	// HasSealed reports whether any sealed note is stored, whatever
	// page it is for: without the key a reader cannot tell which page
	// a sealed row belongs to, only that one may be the page's.
	HasSealed(ctx context.Context) (bool, error)
	// Locked runs fn in one transaction holding the lock of page (its
	// canonical URL) and commits when fn returns nil; an error rolls
	// back every write fn made. Get, Put and Delete called with the
	// context fn receives run inside the transaction. Callers of one
	// page run one after the other, so a check fn makes (the page's
	// highlights, the note's version) still holds when fn writes, for
	// every caller that writes the page's notes under Locked.
	Locked(ctx context.Context, page string, fn func(ctx context.Context) error) error
}
