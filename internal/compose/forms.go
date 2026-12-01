package compose

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// layout is the written statements placed in the sections of the spec.
type layout struct {
	sec SectionSpec
	// labels are the subsections of a free section, in the order the
	// writer first used them.
	labels []string
	by     map[string][]Statement
}

// labelKey folds a label so "Visitors", "visitor" and "VISITORS" are one.
func labelKey(s string) string {
	k := entitylabel.Norm(s)
	if len(k) > 3 {
		k = strings.TrimSuffix(k, "s")
	}
	return k
}

// placed is a written statement with the section and label it lands in.
type placed struct {
	st    Statement
	label string
}

// place puts the body statements into the sections of the spec. A section
// the writer filled beyond its bound spills into the next one: nothing the
// writer stated is dropped here.
func (r *renderer) place(body []Statement) []*layout {
	secs := r.spec.sections()
	base := len(r.spec.Sections) - 1
	idx := map[string]int{}
	for i, sec := range secs {
		idx[sec.ID] = i
	}
	freeAt := -1
	for i, sec := range secs {
		if sec.Free {
			freeAt = i
		}
	}
	lists := make([][]placed, len(secs))
	display := map[string]string{}
	for _, st := range body {
		i, label := base, secs[base].ID
		if k, ok := idx[st.Section]; ok && !secs[k].Free {
			i, label = k, st.Section
		} else if freeAt >= 0 && st.Section != "" {
			i, label = freeAt, secs[freeAt].ID
			if st.Section != secs[freeAt].ID {
				k := labelKey(st.Section)
				if _, ok := display[k]; !ok {
					display[k] = st.Section
				}
				label = display[k]
			}
		}
		lists[i] = append(lists[i], placed{st, label})
	}
	for i, sec := range secs {
		lists[i] = r.bound(sec, lists[i])
	}
	for i := 0; i+1 < len(secs); i++ {
		if m := secs[i].Max; m > 0 && !secs[i].Free && len(lists[i]) > m {
			over := append([]placed(nil), lists[i][m:]...)
			lists[i] = lists[i][:m]
			for k := range over {
				over[k].label = secs[i+1].ID
			}
			lists[i+1] = append(over, lists[i+1]...)
		}
	}
	out := make([]*layout, len(secs))
	for i, sec := range secs {
		l := &layout{sec: sec, by: map[string][]Statement{}}
		for _, p := range lists[i] {
			if _, ok := l.by[p.label]; !ok {
				l.labels = append(l.labels, p.label)
			}
			l.by[p.label] = append(l.by[p.label], p.st)
		}
		out[i] = l
	}
	return out
}

// bound applies the bounds of a section to what the writer put in it,
// counting what it leaves out.
func (r *renderer) bound(sec SectionSpec, in []placed) []placed {
	out := in
	if sec.Free && sec.Labels > 0 {
		count := map[string]int{}
		var order []string
		for _, p := range in {
			if _, ok := count[p.label]; !ok {
				order = append(order, p.label)
			}
			count[p.label]++
		}
		if len(order) > sec.Labels {
			ranked := append([]string(nil), order...)
			sort.SliceStable(ranked, func(i, j int) bool { return count[ranked[i]] > count[ranked[j]] })
			keep := map[string]bool{}
			for _, l := range ranked[:sec.Labels] {
				keep[l] = true
			}
			out = nil
			for _, p := range in {
				if keep[p.label] {
					out = append(out, p)
				}
			}
		}
	}
	if sec.Free && sec.PerLabel > 0 {
		seen := map[string]int{}
		var kept []placed
		for _, p := range out {
			if seen[p.label] < sec.PerLabel {
				kept = append(kept, p)
			}
			seen[p.label]++
		}
		out = kept
	}
	if !sec.Free && sec.Cap > 0 && len(out) > sec.Cap {
		out = out[:sec.Cap]
	}
	r.trimmed += len(in) - len(out)
	return out
}

// render writes the document: the sections in spec order, the thread blocks,
// the folded passages, the not-checked line and the sources. unavailable
// names the groups whose call failed.
func (r *renderer) render(statements []Statement, folds []fold, unavailable []string, sel Selection, query string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", oneLine(query))
	body, side := statements, map[string]Statement{}
	if sel.Structure == Conflicts {
		body, side = r.splitSides(statements)
		r.threadBlocks(&b, side)
	}
	changesHeading := false
	if sel.Structure == Changes {
		changesHeading = r.updateBlock(&b, r.fs.Changes)
	}
	layouts := r.place(body)
	for _, l := range layouts[:len(r.spec.Sections)] {
		r.printSection(&b, l, folds, changesHeading)
	}
	rel := layouts[len(r.spec.Sections):]
	if sel.Structure == Changes && len(rel) == 2 {
		// The updates the writer found are changes: they follow the others
		// under the same heading, before the conflicts.
		r.printSection(&b, rel[1], folds, false)
		rel = rel[:1]
	}
	for _, label := range unavailable {
		fmt.Fprintf(&b, "### %s\n\n%s\n\n", oneLine(label), r.fs.Unavailable)
	}
	if sel.Structure != Conflicts && r.spec.ThreadBlock {
		r.threadBlocks(&b, side)
	}
	for _, l := range rel {
		r.printSection(&b, l, folds, false)
	}
	r.alsoIn(&b, folds)
	if sel.Structure == Conflicts && len(body) == 0 && len(side) == 0 && len(r.shown) == 0 && len(unavailable) == 0 {
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", r.fs.Conflicts, r.fs.NoConflicts)
	}
	r.notChecked(&b)
	r.sourceList(&b)
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// printSection prints one section of the spec.
func (r *renderer) printSection(b *strings.Builder, l *layout, folds []fold, headingDone bool) {
	n := 0
	for _, k := range l.labels {
		n += len(l.by[k])
	}
	switch {
	case l.sec.Free:
		r.freeSection(b, l, folds)
	case l.sec.Order == OrderDate:
		r.datedSection(b, l, folds, headingDone)
	case n > 0:
		r.heading(b, l.sec.Heading)
		for _, k := range l.labels {
			for _, st := range l.by[k] {
				r.line(b, st, "", r.markerIn(l.sec, st))
			}
		}
		b.WriteString("\n")
	}
}

// conflictsPrinted is true once a conflicts heading is on the page.
func (r *renderer) heading(b *strings.Builder, key string) {
	if key == "" {
		return
	}
	h := heading(r.fs, key)
	if h == "" {
		return
	}
	if (key == headingConflicts && r.conflictsHeading) || (key == headingUpdates && r.updatesHeading) {
		return
	}
	r.conflictsHeading = r.conflictsHeading || key == headingConflicts
	r.updatesHeading = r.updatesHeading || key == headingUpdates
	fmt.Fprintf(b, "## %s\n\n", h)
}

// freeSection prints a section the writer labelled: one subsection per
// label, the folded passages that belong to it at its end. A comparison
// lists every subject under every aspect.
func (r *renderer) freeSection(b *strings.Builder, l *layout, folds []fold) {
	if len(l.labels) == 0 {
		return
	}
	sub := "##"
	if l.sec.Heading != "" {
		r.heading(b, l.sec.Heading)
		sub = "###"
	}
	labels := l.labels
	if l.sec.Align && len(r.subjects) >= 2 {
		labels = r.alignedFirst(l)
	}
	for _, k := range labels {
		if k != l.sec.ID && k != "" {
			fmt.Fprintf(b, "%s %s\n\n", sub, capital(oneLine(k)))
		}
		if l.sec.Align && len(r.subjects) >= 2 {
			r.alignedLines(b, l.by[k])
		} else {
			for _, st := range orderStatements(l.by[k], l.sec.Order) {
				r.line(b, st, r.entityPrefix(st), r.marker(st))
			}
		}
		for _, f := range folds {
			if f.section != "" && labelKey(f.section) == labelKey(k) {
				r.foldLine(b, f, "")
			}
		}
		b.WriteString("\n")
	}
}

// alignedFirst orders the aspects of a comparison: those every subject has a
// statement for first, then the others, each group in the writer's order.
func (r *renderer) alignedFirst(l *layout) []string {
	full, partial := []string{}, []string{}
	for _, k := range l.labels {
		seen := map[string]bool{}
		for _, st := range l.by[k] {
			seen[r.subjectOf(st)] = true
		}
		all := true
		for _, s := range r.subjects {
			all = all && seen[s]
		}
		if all {
			full = append(full, k)
		} else {
			partial = append(partial, k)
		}
	}
	return append(full, partial...)
}

// subjectOf is the subject of a comparison a statement is about, "" when it
// is about none of them.
func (r *renderer) subjectOf(st Statement) string {
	return st.Subject
}

// maxPerSubject bounds the statements a subject gets under one aspect.
const maxPerSubject = 2

// alignedLines lists one aspect of a comparison: every subject in the same
// order, each with its statements or the line that the sources say nothing.
func (r *renderer) alignedLines(b *strings.Builder, sts []Statement) {
	for _, subj := range r.subjects {
		prefix := "**" + r.label(subj) + "**:"
		n := 0
		for _, st := range sts {
			if r.subjectOf(st) == subj && n < maxPerSubject {
				r.line(b, st, prefix, r.marker(st))
				n++
			}
		}
		if n == 0 {
			fmt.Fprintf(b, "- %s %s\n", prefix, r.fs.NoStatement)
		}
	}
	for _, st := range sts {
		if r.subjectOf(st) == "" {
			r.line(b, st, "", r.marker(st))
		}
	}
}

// capital upper-cases the first letter of a label.
func capital(s string) string {
	r := []rune(s)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}

// entry is one line of a chronology: a written statement or a folded
// passage, at the date it is placed at.
type entry struct {
	when  string
	st    *Statement
	fold  *fold
	order int
}

// datedSection prints a chronology: dated entries oldest first, written
// statements and folded passages together, those no date can be read for
// last under their own heading.
func (r *renderer) datedSection(b *strings.Builder, l *layout, folds []fold, headingDone bool) {
	var es []entry
	for _, k := range l.labels {
		for i := range l.by[k] {
			st := l.by[k][i]
			es = append(es, entry{when: st.When, st: &st, order: len(es)})
		}
	}
	for i := range folds {
		if folds[i].section == "" && folds[i].whenOK {
			es = append(es, entry{when: folds[i].when, fold: &folds[i], order: len(es)})
		}
	}
	if len(es) == 0 {
		return
	}
	sort.SliceStable(es, func(i, j int) bool {
		if (es[i].when == "") != (es[j].when == "") {
			return es[j].when == ""
		}
		return es[i].when < es[j].when
	})
	if !headingDone || l.sec.Heading != "Changes" {
		r.heading(b, l.sec.Heading)
	}
	undated := false
	for _, e := range es {
		if e.when == "" && !undated {
			undated = true
			fmt.Fprintf(b, "\n### %s\n\n", r.fs.Undated)
		}
		prefix := ""
		if e.when != "" {
			prefix = "**" + e.when + "**"
		}
		if e.st != nil {
			r.line(b, *e.st, prefix, r.marker(*e.st))
		} else {
			r.foldLine(b, *e.fold, prefix)
		}
	}
	b.WriteString("\n")
}

// foldLine prints a passage the writer did not state: a short bullet when
// the statement is in the output language, then the quote and its credit.
func (r *renderer) foldLine(b *strings.Builder, f fold, prefix string) {
	text := f.text
	switch {
	case text != "" && prefix != "":
		text = prefix + " " + text
	case text == "":
		text = prefix
	}
	if text == "" {
		fmt.Fprintf(b, "- > %s\n  %s %s\n", oneLine(f.ev.Quote), citation.Marker(f.ev.ObjectID, f.ev.ClaimID), r.sourceNote(f.ev))
		r.noteCited(f.ev)
		return
	}
	fmt.Fprintf(b, "- %s\n", oneLine(text))
	r.quote(b, f.ev, "  ")
}

// noteCited records a source without printing its quote line.
func (r *renderer) noteCited(e consolidate.Evidence) {
	if !r.cited[e.ObjectID] {
		r.cited[e.ObjectID] = true
		r.sources = append(r.sources, e)
	}
	r.printed[evKey(e)] = true
}

// alsoIn prints the folded passages that belong to no section, grouped under
// one heading.
func (r *renderer) alsoIn(b *strings.Builder, folds []fold) {
	var rest []fold
	for _, f := range folds {
		if f.section == "" && !f.whenOK {
			rest = append(rest, f)
		}
	}
	if len(rest) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", r.fs.AlsoIn)
	for _, f := range rest {
		r.foldLine(b, f, "")
	}
	b.WriteString("\n")
}

// splitSides separates the statements that state one member of a thread,
// which print in the thread block, from the body. Only the conflicts
// structure does this: its body is the threads.
func (r *renderer) splitSides(statements []Statement) (body []Statement, side map[string]Statement) {
	side = map[string]Statement{}
	for _, st := range statements {
		if len(st.IDs) == 1 && r.inThread[st.IDs[0]].ID != "" {
			if _, dup := side[st.IDs[0]]; !dup {
				side[st.IDs[0]] = st
				continue
			}
		}
		body = append(body, st)
	}
	return body, side
}

// markerIn is the marker of a statement printed in sec: a statement of the
// writer's disagreements carries the conflict marker as a thread's does.
func (r *renderer) markerIn(sec SectionSpec, st Statement) string {
	switch {
	case sec.Heading == headingConflicts:
		return r.fs.ConflictMarker
	case sec.ID == sectionUpdates:
		return r.fs.UpdateMarker
	}
	return r.marker(st)
}

// marker is the inline conflict marker of a statement that states a member
// of a thread; a statement that opens with the marker's words has it.
func (r *renderer) marker(st Statement) string {
	if st.Thread == "" {
		return ""
	}
	for _, id := range st.IDs {
		if th, ok := r.inThread[id]; ok {
			m := r.fs.ConflictMarker
			if th.Kind == consolidate.ThreadUpdate {
				m = r.fs.UpdateMarker
			}
			if strings.Contains(st.Text, m) {
				return ""
			}
			return m
		}
	}
	return ""
}

// entityOf is the entity a statement is about: that of its first statement
// that has one.
func (r *renderer) entityOf(st Statement) string {
	for _, id := range st.IDs {
		if es := r.byID[id].Entities; len(es) > 0 {
			best := es[0]
			for _, e := range es {
				if r.groupRank(e) < r.groupRank(best) {
					best = e
				}
			}
			return best
		}
	}
	return ""
}

// entityPrefix names the subject of a comparison statement.
func (r *renderer) entityPrefix(st Statement) string {
	if r.spec.Name != Comparison {
		return ""
	}
	if e := r.entityOf(st); e != "" {
		return "**" + r.label(e) + "**:"
	}
	return ""
}

// orderStatements applies a section's order; ties keep the writer's order.
func orderStatements(sts []Statement, order string) []Statement {
	out := append([]Statement(nil), sts...)
	if order == OrderDate {
		sort.SliceStable(out, func(i, j int) bool {
			di, dj := out[i].When, out[j].When
			if (di == "") != (dj == "") {
				return di != ""
			}
			return di < dj
		})
	}
	return out
}

// notChecked says how many claims no link covers, when links do not reach
// the whole set.
func (r *renderer) notChecked(b *strings.Builder) {
	cov := r.set.Coverage
	if cov.LinkCoverage == consolidate.LinkCoverageFull || cov.Claims == 0 {
		return
	}
	fmt.Fprintf(b, "_%s_\n\n", fmt.Sprintf(r.fs.NotCheckedFor, cov.Claims))
}

// sourceList lists the objects the document cites, once each.
func (r *renderer) sourceList(b *strings.Builder) {
	if len(r.sources) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", r.fs.Sources)
	for _, e := range r.sources {
		fmt.Fprintf(b, "- %s %s\n", citation.Marker(e.ObjectID, ""), r.sourceNote(e))
	}
	b.WriteString("\n")
}
