package service

import (
	"context"
	"fmt"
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
// the caller of ctx sees, oldest first, at
// most MaxPageHighlights; truncated reports more were stored. A
// highlight is an object carrying an anchor (storage.MetadataAnchor) the
// caller's view renders: a restricted viewer whose grant hides the
// content gets no anchor, so not the highlight. Rows come from the
// caller's scoped store; the note, the stance and its history are read
// for the owner only, whatever the scoped row carries.
func (s *Service) PageHighlights(ctx context.Context, source string) ([]PageHighlight, bool, error) {
	return s.pageHighlights(ctx, source, MaxPageHighlights)
}

func (s *Service) pageHighlights(ctx context.Context, source string, limit int) ([]PageHighlight, bool, error) {
	objs := s.Store(ctx).Objects()
	rows, _, err := objs.List(ctx, storage.ObjectFilter{
		PageSource: source, HasAnchor: true, Sort: "created_at", Dir: "asc", Limit: limit + 1,
	})
	if err != nil {
		return nil, false, fmt.Errorf("page highlights: %w", err)
	}
	truncated := len(rows) > limit
	if truncated {
		rows = rows[:limit]
	}
	v, ok := sharing.FromContext(ctx)
	owner := ok && v.IsUnrestricted()
	out := make([]PageHighlight, 0, len(rows))
	for _, o := range rows {
		a, ok := storage.AnchorOf(o.Metadata)
		if !ok {
			continue
		}
		if o.Encrypted {
			if err := s.DecryptObject(ctx, o); err != nil {
				return nil, false, fmt.Errorf("page highlights: %w", err)
			}
		}
		h := PageHighlight{ObjectID: o.ID, Anchor: a, CreatedAt: o.CreatedAt, Owner: owner}
		if owner {
			h.Note = o.InboxNote
			h.Stance = o.Stance
			if h.StanceHistory, err = objs.StanceHistory(ctx, o.ID); err != nil {
				return nil, false, fmt.Errorf("page highlights: stance history %s: %w", o.ID, err)
			}
		}
		out = append(out, h)
	}
	return out, truncated, nil
}
