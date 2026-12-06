package content

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// packed is one object ready for the prompt: its id, title and the text
// that fits.
type packed struct {
	obj   *storage.KnowledgeObject
	title string
	// text is what the prompt carries, cut to fit; full is the object's
	// whole text, which a template quote is checked against.
	text, full string
}

// Per-object text bounds, in characters, within the call's budget.
const (
	minObjectChars = 500
	maxObjectChars = 6000
)

// objectTitle is the metadata title or, failing that, the first summary.
func objectTitle(o *storage.KnowledgeObject) string {
	if t, ok := o.Metadata["title"].(string); ok && strings.TrimSpace(t) != "" {
		return strings.TrimSpace(t)
	}
	if len(o.Summaries) > 0 {
		return strings.TrimSpace(o.Summaries[0])
	}
	return ""
}

// objectText is the text a generation reads from o: its body, else its
// sections, else its summaries.
func objectText(o *storage.KnowledgeObject) string {
	if b := projection.BodyText(o); b != "" {
		return b
	}
	var parts []string
	for _, sec := range projection.ProjectDocument(o).Sections {
		if sec.Content != "" {
			parts = append(parts, sec.Content)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n\n")
	}
	return strings.Join(o.Summaries, "\n")
}

// clip cuts s to at most n runes, marking the cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + " [...]"
}

// pack takes candidates in rank order into budget characters. An object
// is loaded whole (load, when set, resolves externalized and encrypted
// content; an object it cannot load is dropped) and cut to a per-object
// bound. The first object is always packed. The rest left out are
// counted in dropped.
func pack(ctx context.Context, cands []*storage.KnowledgeObject, load func(context.Context, string) (*storage.KnowledgeObject, error), budget int) (used []packed, dropped int) {
	perObject := min(maxObjectChars, max(minObjectChars, budget/4))
	left := budget
	for i, c := range cands {
		if len(used) > 0 && left < minObjectChars/2 {
			dropped += len(cands) - i
			break
		}
		o := c
		if load != nil {
			full, err := load(ctx, c.ID)
			if err != nil {
				dropped++
				continue
			}
			o = full
		}
		full := objectText(o)
		text := clip(full, min(perObject, max(left, minObjectChars/2)))
		cost := utf8.RuneCountInString(text) + utf8.RuneCountInString(objectTitle(o))
		if len(used) > 0 && cost > left {
			dropped++
			continue
		}
		used = append(used, packed{obj: o, title: objectTitle(o), text: text, full: full})
		left -= cost
	}
	return used, dropped
}
