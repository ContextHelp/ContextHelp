// Package tagfilter is the tag-selection grammar of --tagged and its REST
// and MCP twins, in the Lucene/Elasticsearch must/should style.
//
//	a,b,c      any: at least one of the tags (plain tags are optional)
//	+a,+b,+c   all: every tag required
//	+a,b,+c    a and c required; b optional, it only ranks
//
// A list is a comma list, repeated, or both; values concatenate in order
// and duplicates collapse, a required mark winning over a plain one. A
// leading "+" marks a tag required. With any "+" tag, every "+" tag must
// match and the plain tags only rank; with none, one plain tag must match.
// Only commas separate tags: a label may hold spaces and, past the first
// character, "+". Matching ignores case and reads an enabled joiner as a space (taglabel.MatchKey): "design" selects
// objects tagged Design or design, and "Design,design" is one tag. A
// leading "-" is reserved for exclusion and refused.
//
// Ranking counts every selected tag an object carries, required or plain
// alike: results matching more of the listed tags rank first.
package tagfilter

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Tag is one label of a Filter.
type Tag struct {
	Label    string
	Required bool // a leading "+": the object must carry it
	// Spellings are the stored labels equal to Label under taglabel.MatchKey,
	// set by Resolve. Stores that match labels exactly (SQL IN) match
	// these; empty after Resolve means no object carries the tag.
	Spellings []string
}

// Filter selects objects by tag label. The zero Filter selects all.
type Filter struct {
	Tags []Tag
}

// Error is a malformed tag list.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

func bad(format string, args ...any) error { return &Error{fmt.Sprintf(format, args...)} }

// One is the filter for a single plain tag.
func One(label string) Filter { return Filter{Tags: []Tag{{Label: label}}} }

// Parse reads tag list values as flags or parameters hand them over. No
// values is the zero Filter.
//
// A term is an optional operator, then a tag. The operator is a "+" as
// the term's first character, and nothing else: "+design" is design,
// required. The tag then takes the hint rule's leading "#" (every "#" at
// its start is dropped, taglabel.Parse), so "#Design" and "+#design" name
// design, and "#+design" is the plain tag "+design". A tag the hint rule
// refuses (taglabel.Check) is refused here too.
func Parse(vals []string) (Filter, error) {
	if len(vals) == 0 {
		return Filter{}, nil
	}
	var f Filter
	at := map[string]int{} // taglabel.MatchKey -> index in f.Tags
	for _, v := range vals {
		// Commas only: a label may hold spaces ("machine learning").
		for _, seg := range strings.Split(v, ",") {
			tok := strings.TrimSpace(seg)
			if tok == "" {
				return Filter{}, bad("empty tag in %q", v)
			}
			if strings.HasPrefix(tok, "-") {
				return Filter{}, bad("%q: exclusion (a leading \"-\") is not supported yet", tok)
			}
			label, required := strings.CutPrefix(tok, "+")
			if label = strings.TrimSpace(label); label == "" {
				return Filter{}, bad("empty tag %q: \"+\" needs a label", tok)
			}
			if strings.HasPrefix(label, "-") && required {
				return Filter{}, bad("%q: exclusion (a leading \"-\") is not supported yet", tok)
			}
			if label = strings.TrimSpace(strings.TrimLeft(label, "#")); label == "" {
				return Filter{}, bad("empty tag %q: \"#\" needs a label", tok)
			}
			if err := taglabel.Check(label); err != nil {
				return Filter{}, bad("%s", err.Error())
			}
			k := taglabel.MatchKey(label)
			if i, ok := at[k]; ok {
				// A repeat keeps the first position; required wins.
				f.Tags[i].Required = f.Tags[i].Required || required
				continue
			}
			at[k] = len(f.Tags)
			f.Tags = append(f.Tags, Tag{Label: label, Required: required})
		}
	}
	return f, nil
}

// IsZero reports a filter that selects everything.
func (f Filter) IsZero() bool { return len(f.Tags) == 0 }

// Labels is every label, in order.
func (f Filter) Labels() []string { return f.pick(func(Tag) bool { return true }) }

// Required is the labels an object must all carry: the "+" tags. Empty
// when none is marked, and then one of Labels suffices.
func (f Filter) Required() []string { return f.pick(func(t Tag) bool { return t.Required }) }

// HasRequired reports at least one "+" tag.
func (f Filter) HasRequired() bool {
	return slices.ContainsFunc(f.Tags, func(t Tag) bool { return t.Required })
}

func (f Filter) pick(keep func(Tag) bool) []string {
	var out []string
	for _, t := range f.Tags {
		if keep(t) {
			out = append(out, t.Label)
		}
	}
	return out
}

// Match reports whether an object carrying labels passes the filter: every
// required tag, or with none marked, at least one tag.
func (f Filter) Match(labels []string) bool {
	if f.IsZero() {
		return true
	}
	if f.HasRequired() {
		for _, l := range f.Required() {
			if !carries(labels, l) {
				return false
			}
		}
		return true
	}
	return slices.ContainsFunc(f.Tags, func(t Tag) bool { return carries(labels, t.Label) })
}

// carries reports a label among labels equal to l under taglabel.MatchKey.
func carries(labels []string, l string) bool {
	k := taglabel.MatchKey(l)
	return slices.ContainsFunc(labels, func(x string) bool { return taglabel.MatchKey(x) == k })
}

// Resolve is f with each tag's Spellings set to the labels of stored
// equal to it under taglabel.MatchKey, in stored order, each once. A tag no
// stored label matches gets none and selects nothing.
func (f Filter) Resolve(stored []string) Filter { return f.ResolveKeys(GroupByKey(stored)) }

// ResolveKeys is Resolve over labels already grouped by GroupByKey.
func (f Filter) ResolveKeys(byKey map[string][]string) Filter {
	out := Filter{Tags: make([]Tag, len(f.Tags))}
	for i, t := range f.Tags {
		t.Spellings = slices.Clone(byKey[taglabel.MatchKey(t.Label)])
		out.Tags[i] = t
	}
	return out
}

// GroupByKey groups labels by taglabel.MatchKey, in order, each label once;
// empty labels are skipped.
func GroupByKey(labels []string) map[string][]string {
	byKey := make(map[string][]string)
	seen := make(map[string]bool, len(labels))
	for _, l := range labels {
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		k := taglabel.MatchKey(l)
		byKey[k] = append(byKey[k], l)
	}
	return byKey
}

// Matched counts the selected tags labels carry, required and plain alike.
// It is the ranking key: results matching more of the listed tags rank
// first.
func (f Filter) Matched(labels []string) int {
	n := 0
	for _, t := range f.Tags {
		if carries(labels, t.Label) {
			n++
		}
	}
	return n
}

// Ranks reports whether ordering by Matched can reorder results. It cannot
// when every selected object has the same count: a single tag, or a list
// of required tags only. Cursors that need a fixed order refuse a filter
// that Ranks (two or more tags with none required, or a plain tag beside a
// required one).
func (f Filter) Ranks() bool {
	if f.HasRequired() {
		return slices.ContainsFunc(f.Tags, func(t Tag) bool { return !t.Required })
	}
	return len(f.Tags) >= 2
}

// String is the filter in the grammar Parse reads, the REST and MCP wire
// form.
func (f Filter) String() string {
	parts := make([]string, len(f.Tags))
	for i, t := range f.Tags {
		parts[i] = t.Label
		if t.Required {
			parts[i] = "+" + parts[i]
		}
	}
	return strings.Join(parts, ",")
}

// ErrInvalid matches every *Error under errors.Is.
var ErrInvalid = errors.New("invalid tag filter")

// Is makes errors.Is(err, ErrInvalid) true for a malformed list.
func (e *Error) Is(target error) bool { return target == ErrInvalid }
