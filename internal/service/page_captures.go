package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MaxPageHighlights caps the highlights one page lookup returns.
const MaxPageHighlights = 500

// MaxPageSourceBytes bounds the source a page lookup (PageHighlights,
// ListItems) names: a URL, not a payload.
const MaxPageSourceBytes = 8 << 10

// ParamError is a request value the service refuses before reading
// anything: Param names it, the message says why. Transports answer it
// as an invalid parameter.
type ParamError struct {
	Param string
	Msg   string
}

func (e *ParamError) Error() string { return e.Msg }

// checkPageSource refuses a page source over MaxPageSourceBytes.
func checkPageSource(source string) error {
	if len(source) > MaxPageSourceBytes {
		return &ParamError{Param: "source", Msg: fmt.Sprintf("source is %d bytes, the limit is %d", len(source), MaxPageSourceBytes)}
	}
	return nil
}

// PageHighlight is one highlight capture of a page: the object, the
// text-quote anchor a client repaints it by and when it was captured.
// Note, Stance, StanceHistory and HighlightColor are the owner's alone:
// they are read, and marshalled, only when the service set the owner
// flag from the caller's viewer. A highlight built any other way
// marshals as any caller other than the owner gets it: no note, stance,
// stance history or highlight colour key.
type PageHighlight struct {
	ObjectID       string
	Anchor         storage.QuoteAnchor
	Note           string
	CreatedAt      time.Time
	Stance         *storage.Stance
	StanceHistory  []storage.StanceChange
	HighlightColor *storage.HighlightColor

	owner bool
}

// Owner reports whether h carries the owner's fields.
func (h PageHighlight) Owner() bool { return h.owner }

// pageHighlightWire is a highlight as any caller gets it.
type pageHighlightWire struct {
	ObjectID  string              `json:"object_id"`
	Anchor    storage.QuoteAnchor `json:"anchor"`
	CreatedAt time.Time           `json:"created_at"`
}

// ownerPageHighlightWire is a highlight as the owner gets it: note,
// stance, history and colour always present ("", null, [] and null when
// none).
type ownerPageHighlightWire struct {
	pageHighlightWire
	Note           string                  `json:"note"`
	Stance         *storage.Stance         `json:"stance"`
	StanceHistory  []storage.StanceChange  `json:"stance_history"`
	HighlightColor *storage.HighlightColor `json:"highlight_color"`
}

// MarshalJSON writes h in the owner's shape when the owner flag is set,
// else without the owner's keys.
func (h PageHighlight) MarshalJSON() ([]byte, error) {
	base := pageHighlightWire{ObjectID: h.ObjectID, Anchor: h.Anchor, CreatedAt: h.CreatedAt.UTC()}
	if !h.owner {
		return json.Marshal(base)
	}
	hist := h.StanceHistory
	if hist == nil {
		hist = []storage.StanceChange{}
	}
	return json.Marshal(ownerPageHighlightWire{pageHighlightWire: base, Note: h.Note, Stance: h.Stance, StanceHistory: hist, HighlightColor: h.HighlightColor})
}

// UnmarshalJSON reads a served highlight back as served: the owner's
// shape (a stance_history key) sets the owner flag. A client reads it
// to render; the server never decodes a highlight.
func (h *PageHighlight) UnmarshalJSON(b []byte) error {
	var w struct {
		ownerPageHighlightWire
		StanceHistory *[]storage.StanceChange `json:"stance_history"`
	}
	if err := json.Unmarshal(b, &w); err != nil {
		return err
	}
	*h = PageHighlight{ObjectID: w.ObjectID, Anchor: w.Anchor, CreatedAt: w.CreatedAt}
	if w.StanceHistory != nil {
		h.owner = true
		h.Note, h.Stance, h.StanceHistory, h.HighlightColor = w.Note, w.Stance, *w.StanceHistory, w.HighlightColor
	}
	return nil
}

// PageHighlightsResult is one page of PageHighlights, the body GET
// /captures serves: the rows ([] when none), their count and the cursor
// of the next page (null on the last).
type PageHighlightsResult struct {
	Data       []PageHighlight `json:"data"`
	Total      int             `json:"total"`
	NextCursor *string         `json:"next_cursor"`
}

// PageHighlights returns the highlight captures of the page at source
// (its canonical URL: the object's source, its source_key, or a
// selection's key <source>#sel:<hash>; storage.ObjectFilter.PageSource)
// the caller of ctx sees, oldest first (created_at, then ID), a page of
// at most MaxPageHighlights, and the cursor of the next page, nil when
// this page is the last. source is required and at most
// MaxPageSourceBytes (else *ParamError). cursor is "" or a cursor an
// earlier page of the same source handed out; any other is
// ErrInvalidCursor. A cursor is a position only: every page re-reads the
// caller's own scoped store, so a cursor handed out to another caller
// shows no more than a fresh lookup would. A highlight is an object
// carrying an anchor (storage.MetadataAnchor) the caller's view renders:
// a restricted viewer whose grant hides the content gets no anchor, so
// not the highlight. The note, the stance, its history and the
// highlight colour are read for the owner only, whatever the scoped row
// carries.
func (s *Service) PageHighlights(ctx context.Context, source, cursor string) (PageHighlightsResult, error) {
	if source == "" {
		return PageHighlightsResult{}, &ParamError{Param: "source", Msg: "source is required"}
	}
	if err := checkPageSource(source); err != nil {
		return PageHighlightsResult{}, err
	}
	hs, next, err := s.pageHighlights(ctx, source, cursor, MaxPageHighlights)
	if err != nil {
		return PageHighlightsResult{}, err
	}
	res := PageHighlightsResult{Data: hs, Total: len(hs)}
	if next != "" {
		res.NextCursor = &next
	}
	return res, nil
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
		h := PageHighlight{ObjectID: o.ID, Anchor: hi.a, CreatedAt: o.CreatedAt, owner: owner}
		if owner {
			h.Note = o.InboxNote
			h.Stance = o.Stance
			h.HighlightColor = o.HighlightColor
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
