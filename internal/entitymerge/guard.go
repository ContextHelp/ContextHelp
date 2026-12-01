package entitymerge

import (
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MetaSameAs is the key of Entity.Metadata that lists the external
// identifiers of an entity (a Wikidata or registry URL). Two entities
// that share one are the same; two that each carry some and share none
// are not.
const MetaSameAs = "same_as"

// sameAs returns the external identifiers of e: its same_as metadata
// and its registry URL.
func sameAs(e *storage.Entity) []string {
	var out []string
	switch v := e.Metadata[MetaSameAs].(type) {
	case string:
		out = append(out, v)
	case []string:
		out = append(out, v...)
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	if e.RegistryURL != "" {
		out = append(out, e.RegistryURL)
	}
	out = slices.DeleteFunc(out, func(s string) bool { return s == "" })
	slices.Sort(out)
	return slices.Compact(out)
}

// qualifiers returns the disambiguating qualifiers the labels of an
// entity attach to the name key ("Paris, Texas" qualifies paris with
// texas).
func qualifiers(labels []storage.EntityLabel, key string) []string {
	var out []string
	for _, l := range labels {
		if l.Kind == storage.LabelKindFormer {
			continue
		}
		if base, q := entitylabel.Qualifier(l.Label); q != "" && base == key {
			out = append(out, q)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Homonym is the same-namespace guard of the deterministic merge: two
// entities that carry a label with the same match key key are held
// back, not joined, when what else is known says they are two things
// that share a name. It returns why, or "" when nothing says so.
//
//   - Each carries external identifiers and they share none.
//   - One names itself with a disambiguating qualifier (a label written
//     "Paris, Texas" or "Mercury (planet)") and the other does not, or
//     both do and the qualifiers differ: the bare name is then a
//     shortcut that points at either.
//
// la and lb are the labels of a and b.
func Homonym(a, b *storage.Entity, la, lb []storage.EntityLabel, key string) string {
	sa, sb := sameAs(a), sameAs(b)
	if len(sa) > 0 && len(sb) > 0 && !slices.ContainsFunc(sa, func(s string) bool { return slices.Contains(sb, s) }) {
		return "different external identifiers"
	}
	qa, qb := qualifiers(la, key), qualifiers(lb, key)
	switch {
	case len(qa) == 0 && len(qb) == 0:
		return ""
	case !slices.ContainsFunc(qa, func(s string) bool { return slices.Contains(qb, s) }):
		return "named with different qualifiers"
	}
	return ""
}
