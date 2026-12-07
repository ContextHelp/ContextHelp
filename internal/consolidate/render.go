package consolidate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// Render writes the set as text: statements grouped by entity, then the
// threads that conflict or replace one another with both sides, then a
// coverage line. Every statement shows each evidence quote verbatim, in
// the language it was written in, with its object. The fixed words come
// from doclang for the set's language; nothing is translated.
func Render(set *KnowledgeSet) string {
	fs, ok := doclang.FixedStringsFor(set.Language)
	if !ok {
		fs, _ = doclang.FixedStringsFor(doclang.DefaultMainLanguage)
	}
	labels := map[string]string{}
	for _, e := range set.Entities {
		labels[e.Slug] = e.Label
	}
	byID := map[string]Statement{}
	inThread := map[string]bool{}
	for _, s := range set.Statements {
		byID[s.ID] = s
		if s.Thread != "" {
			inThread[s.ID] = true
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s\n\n", set.Query, coverageLine(set))

	groups := map[string][]Statement{}
	var order []string
	for _, s := range set.Statements {
		if inThread[s.ID] {
			continue
		}
		key := ""
		if len(s.Entities) > 0 {
			key = s.Entities[0]
		}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], s)
	}
	best := map[string]float64{}
	for key, ss := range groups {
		for _, s := range ss {
			best[key] = max(best[key], s.Score)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		if best[order[i]] != best[order[j]] {
			return best[order[i]] > best[order[j]]
		}
		return groupRank(set, order[i]) < groupRank(set, order[j])
	})
	if len(order) > 0 {
		fmt.Fprintf(&b, "## %s\n\n", fs.KeyFacts)
	}
	for _, key := range order {
		if key != "" {
			fmt.Fprintf(&b, "### %s\n\n", labelOf(labels, key))
		}
		for _, s := range groups[key] {
			writeStatement(&b, s, "")
		}
		b.WriteString("\n")
	}
	if len(set.Threads) > 0 {
		fmt.Fprintf(&b, "## %s\n\n", fs.Conflicts)
		for _, th := range set.Threads {
			writeThread(&b, th, byID, fs)
		}
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func labelOf(labels map[string]string, slug string) string {
	if l := labels[slug]; l != "" {
		return l
	}
	return slug
}

// groupRank orders entity groups: the set's entities in their order, the
// statements about none last.
func groupRank(set *KnowledgeSet, slug string) int {
	for i, e := range set.Entities {
		if e.Slug == slug {
			return i
		}
	}
	if slug == "" {
		return 1 << 20
	}
	return 1 << 10
}

func coverageLine(set *KnowledgeSet) string {
	c := set.Coverage
	langs := make([]string, 0, len(c.Languages))
	for l, n := range c.Languages {
		langs = append(langs, fmt.Sprintf("%s %d", l, n))
	}
	sort.Strings(langs)
	line := fmt.Sprintf("%d statements from %d objects", c.Statements, c.Objects)
	if len(langs) > 0 {
		line += " (" + strings.Join(langs, ", ") + ")"
	}
	line += fmt.Sprintf("; coverage %s; links %s", c.Basis, c.LinkCoverage)
	if c.Truncated {
		line += fmt.Sprintf("; truncated by %s", strings.Join(c.TruncatedBy, ", "))
	}
	if set.Next != "" {
		line += fmt.Sprintf("; next %s", set.Next)
	}
	return line
}

func writeStatement(b *strings.Builder, s Statement, marker string) {
	head := s.Text
	meta := []string{}
	if s.Lang != "" {
		meta = append(meta, s.Lang)
	}
	if s.AsOf != "" {
		meta = append(meta, s.AsOf)
	}
	if marker != "" {
		meta = append(meta, marker)
	}
	if len(meta) > 0 {
		head += " (" + strings.Join(meta, ", ") + ")"
	}
	fmt.Fprintf(b, "- %s\n", head)
	for _, e := range s.Evidence {
		src := "[ref:" + e.ObjectID + "]"
		if e.Title != "" {
			src = e.Title + " " + src
		}
		if e.ClaimID != "" {
			src += " " + e.ClaimID
		}
		if e.Timestamp != "" {
			src += " " + e.Timestamp
		}
		fmt.Fprintf(b, "  > %s\n  %s", oneLine(e.Quote), src)
		if e.Lang != "" {
			fmt.Fprintf(b, " (%s)", e.Lang)
		}
		b.WriteString("\n")
	}
	if s.MoreEvidence > 0 {
		fmt.Fprintf(b, "  + %d\n", s.MoreEvidence)
	}
}

func writeThread(b *strings.Builder, th Thread, byID map[string]Statement, fs doclang.FixedStrings) {
	fmt.Fprintf(b, "%s\n", fs.ConflictMarker)
	for _, id := range th.Statements {
		s, ok := byID[id]
		if !ok {
			continue
		}
		marker := ""
		switch s.Role {
		case RoleCurrent:
			marker = fs.Current
		case RoleSuperseded:
			marker = fs.Earlier
		}
		writeStatement(b, s, marker)
	}
	b.WriteString("\n")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Merge joins the consecutive pages of one query into one set: the
// statements and threads of every page in order, the entities, facets and
// totals of the first, the cursor of the last. A set no page was cut from
// the end of is not truncated by the page bound.
func Merge(pages []*KnowledgeSet) *KnowledgeSet {
	if len(pages) == 0 {
		return nil
	}
	out := *pages[0]
	out.Statements = append([]Statement(nil), pages[0].Statements...)
	out.Threads = append([]Thread(nil), pages[0].Threads...)
	cov := pages[0].Coverage
	for _, p := range pages[1:] {
		out.Statements = append(out.Statements, p.Statements...)
		out.Threads = append(out.Threads, p.Threads...)
		cov.Returned += p.Coverage.Returned
		cov.ThreadOverflow += p.Coverage.ThreadOverflow
		cov.TruncatedBy = dedupe(append(append([]string(nil), cov.TruncatedBy...), p.Coverage.TruncatedBy...))
	}
	out.Next = pages[len(pages)-1].Next
	cov.Truncated = out.Next != "" || len(cov.TruncatedBy) > 0
	if out.Next == "" {
		kept := cov.TruncatedBy[:0:0]
		for _, r := range cov.TruncatedBy {
			if r != TruncStatements && r != TruncPerObject {
				kept = append(kept, r)
			}
		}
		cov.TruncatedBy = kept
		cov.Truncated = len(kept) > 0
	}
	out.Coverage = cov
	return &out
}
