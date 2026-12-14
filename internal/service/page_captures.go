package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MaxPageHighlights caps the highlights one page lookup returns.
const MaxPageHighlights = 500

// PageHighlight is one highlight capture of a page: the object, the
// text-quote anchor a client repaints it by and when it was captured.
// Note, Stance and StanceHistory are the owner's alone: Owner reports
// whether they were read at all, and for any other caller they are
// empty.
type PageHighlight struct {
	ObjectID      string
	Anchor        storage.QuoteAnchor
	Note          string
	CreatedAt     time.Time
	Owner         bool
	Stance        *storage.Stance
	StanceHistory []storage.StanceChange
}

// PageHighlights returns the highlight captures of the page at source
// (its canonical URL: the object's source, its source_key, or a
// selection's key <source>#sel:<hash>; storage.ObjectFilter.PageSource)
// the caller of ctx sees, oldest first (created_at, then ID), a page of
// at most MaxPageHighlights, and the cursor of the next page, "" when
// this page is the last. cursor is "" or a cursor an earlier page of the
// same source handed out; any other is ErrInvalidCursor. A cursor is a
// position only: every page re-reads the caller's own scoped store, so
// a cursor handed out to another caller shows no more than a fresh
// lookup would. A highlight is an object carrying an anchor
// (storage.MetadataAnchor) the caller's view renders: a restricted
// viewer whose grant hides the content gets no anchor, so not the
// highlight. The note, the stance and its history are read for the
// owner only, whatever the scoped row carries.
func (s *Service) PageHighlights(ctx context.Context, source, cursor string) ([]PageHighlight, string, error) {
	return s.pageHighlights(ctx, source, cursor, MaxPageHighlights)
}

func (s *Service) pageHighlights(ctx context.Context, source, cursor string, limit int) ([]PageHighlight, string, error) {
	after, err := decodePageCursor(source, cursor)
	if err != nil {
		return nil, "", err
	}
	objs := s.Store(ctx).Objects()
	// Fill limit+1 rendered highlights (the extra one says another page
	// exists), reading on past rows the caller's view renders no anchor
	// for; the cursor names a returned row only, never a skipped one.
	type hit struct {
		o *storage.KnowledgeObject
		a storage.QuoteAnchor
	}
	var hits []hit
	pos := after
	for len(hits) <= limit {
		want := limit + 1 - len(hits)
		rows, _, err := objs.List(ctx, storage.ObjectFilter{
			PageSource: source, HasAnchor: true, Sort: storage.SortCreatedID, Dir: "asc", AfterKey: pos, Limit: want,
		})
		if err != nil {
			return nil, "", fmt.Errorf("page highlights: %w", err)
		}
		for _, o := range rows {
			pos = &storage.ObjectPosition{CreatedAt: o.CreatedAt, ID: o.ID}
			if a, ok := storage.AnchorOf(o.Metadata); ok {
				hits = append(hits, hit{o, a})
			}
		}
		if len(rows) < want {
			break
		}
	}
	next := ""
	if len(hits) > limit {
		hits = hits[:limit]
		last := hits[limit-1].o
		next = encodePageCursor(source, last.CreatedAt, last.ID)
	}
	v, ok := sharing.FromContext(ctx)
	owner := ok && v.IsUnrestricted()
	out := make([]PageHighlight, 0, len(hits))
	for _, hi := range hits {
		o := hi.o
		if o.Encrypted {
			if err := s.DecryptObject(ctx, o); err != nil {
				return nil, "", fmt.Errorf("page highlights: %w", err)
			}
		}
		h := PageHighlight{ObjectID: o.ID, Anchor: hi.a, CreatedAt: o.CreatedAt, Owner: owner}
		if owner {
			h.Note = o.InboxNote
			h.Stance = o.Stance
			if h.StanceHistory, err = objs.StanceHistory(ctx, o.ID); err != nil {
				return nil, "", fmt.Errorf("page highlights: stance history %s: %w", o.ID, err)
			}
		}
		out = append(out, h)
	}
	return out, next, nil
}

// pageCursorSumBytes is how much of the checksum a page cursor carries.
const pageCursorSumBytes = 8

// encodePageCursor is the opaque cursor after the highlight (at, id) of
// the page source: the position and a checksum over it and the source,
// so an edited cursor, or one moved to another page, is refused. The
// checksum is no secret and grants nothing: the position re-reads the
// caller's own scoped store.
func encodePageCursor(source string, at time.Time, id string) string {
	pos := at.UTC().Format(time.RFC3339Nano) + "|" + id
	return base64.RawURLEncoding.EncodeToString(append(pageCursorSum(source, pos), pos...))
}

func decodePageCursor(source, cursor string) (*storage.ObjectPosition, error) {
	if cursor == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(cursor)
	if err != nil || len(raw) <= pageCursorSumBytes {
		return nil, ErrInvalidCursor
	}
	sum, pos := raw[:pageCursorSumBytes], string(raw[pageCursorSumBytes:])
	if subtle.ConstantTimeCompare(sum, pageCursorSum(source, pos)) != 1 {
		return nil, ErrInvalidCursor
	}
	at, id, ok := strings.Cut(pos, "|")
	if !ok || id == "" {
		return nil, ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	return &storage.ObjectPosition{CreatedAt: t, ID: id}, nil
}

func pageCursorSum(source, pos string) []byte {
	h := sha256.Sum256([]byte("page-captures\x00" + source + "\x00" + pos))
	return h[:pageCursorSumBytes]
}
