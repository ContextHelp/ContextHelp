package storage

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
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
	// Note is the note's text, or the sealed text when Sealed; "" once
	// cleared.
	Note string
	// Sealed says Key is a keyed hash and Note, when not "", sealed
	// text. It is the note's own state: once a page's note is sealed,
	// every later write of it is sealed too, whatever the page's
	// highlights are then.
	Sealed bool
	// Version counts the page's note writes from 1, across both keys:
	// the writer stores the next one. A cleared note is a row with an
	// empty Note that keeps counting.
	Version   int64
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
	// Put stores n under n.Key (n.Version, at least 1, as given),
	// replacing the note stored there, and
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

// MaxPageURLBytes is the longest page URL a page note is kept for.
const MaxPageURLBytes = 8 << 10

// IsPageAddress reports whether s is a page address a set note can be
// kept for: an absolute http or https URL with a host, at most
// MaxPageURLBytes. A source label ("slack:general", "cli") is no page.
func IsPageAddress(s string) bool {
	if s == "" || len(s) > MaxPageURLBytes {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// PagesOf names the pages whose highlights o can be: its source, its
// source key and, for a selection key, the page before
// SelectionKeyMark; each once, and only page addresses (IsPageAddress).
func PagesOf(o *KnowledgeObject) []string {
	var pages []string
	add := func(p string) {
		if !IsPageAddress(p) {
			return
		}
		for _, have := range pages {
			if have == p {
				return
			}
		}
		pages = append(pages, p)
	}
	add(o.Source)
	add(o.SourceKey)
	if page, _, ok := strings.Cut(o.SourceKey, SelectionKeyMark); ok {
		add(page)
	}
	return pages
}

// EncryptedCapturePages names, each once, the pages (PagesOf) of
// every encrypted capture in objs, a highlight or not (an encrypted
// selection keeps no anchor). A page one of them lands on keeps no
// plain note.
func EncryptedCapturePages(objs []KnowledgeObject) []string {
	seen := map[string]bool{}
	var pages []string
	for i := range objs {
		o := &objs[i]
		if !o.Encrypted {
			continue
		}
		for _, p := range PagesOf(o) {
			if !seen[p] {
				seen[p] = true
				pages = append(pages, p)
			}
		}
	}
	return pages
}

// ErrPlainPageNote refuses an encrypted capture to a writer that
// cannot seal the plain note its page holds.
var ErrPlainPageNote = errors.New("the page of an encrypted capture holds a plain set note this writer cannot seal")

// RefusePlainPageNotes is the check of a writer with no key (a direct
// write into another instance's database, say) before it stores objs:
// ErrPlainPageNote when a page of an encrypted capture in objs holds
// a plain note with text, so no plain note ever lies beside sealed
// content. The error names neither the page nor the note. A cleared
// plain row holds no text and is no refusal.
func RefusePlainPageNotes(ctx context.Context, notes PageNoteStore, objs []KnowledgeObject) error {
	for _, page := range EncryptedCapturePages(objs) {
		n, err := notes.Get(ctx, page)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return fmt.Errorf("page note: %w", err)
		}
		if n.Note != "" {
			return fmt.Errorf("%w: store it through the instance's own daemon, which seals the note", ErrPlainPageNote)
		}
	}
	return nil
}
