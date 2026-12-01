package compose

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Written is a statement the model wrote, with the numbers it gave already
// resolved to statement IDs of the set. Code attaches everything else.
type Written struct {
	// Section is the section it belongs to: a spec section ID, or the
	// label the writer gave in a free-form structure.
	Section string `json:"section"`
	Text    string `json:"text"`
	// IDs are the statements of the set it states; at least one.
	IDs []string `json:"ids"`
}

// Statement is a written statement as the result carries it: the text the
// model wrote, and the credits code attached from the stored claims.
type Statement struct {
	Section string   `json:"section"`
	Text    string   `json:"text"`
	IDs     []string `json:"ids"`
	// Date is the earliest date of the statements it states.
	Date string `json:"date,omitempty"`
	// Evidence are the quotes printed under the statement, verbatim and in
	// the language they were written in, each at its offsets in its
	// object's text.
	Evidence []consolidate.Evidence `json:"evidence"`
	// Thread is set when the statement states a member of a conflict or
	// update thread.
	Thread string `json:"thread,omitempty"`
}

// quoteRunes caps a printed quote.
const defaultQuoteRunes = 300

// maxQuotesPerStatement bounds the quotes printed under one statement.
const maxQuotesPerStatement = 8

// renderer turns written statements and the set into the document.
type renderer struct {
	spec     Spec
	fs       doclang.FixedStrings
	set      *consolidate.KnowledgeSet
	byID     map[string]consolidate.Statement
	rank     map[string]int // statement ID -> position in the set
	inThread map[string]consolidate.Thread
	labels   map[string]string
	quoteMax int
	sources  []consolidate.Evidence // first evidence of each cited object
	cited    map[string]bool
	// conflictsHeading is true once the conflicts heading is printed.
	conflictsHeading bool
	// lang is the output language.
	lang string
}

func newRenderer(spec Spec, fs doclang.FixedStrings, lang string, set *consolidate.KnowledgeSet, quoteMax int) *renderer {
	r := &renderer{
		lang: lang,
		spec: spec, fs: fs, set: set, byID: map[string]consolidate.Statement{}, rank: map[string]int{},
		inThread: map[string]consolidate.Thread{}, labels: map[string]string{}, quoteMax: quoteMax, cited: map[string]bool{},
	}
	if r.quoteMax <= 0 {
		r.quoteMax = defaultQuoteRunes
	}
	for i, s := range set.Statements {
		r.byID[s.ID] = s
		r.rank[s.ID] = i
	}
	for _, th := range set.Threads {
		for _, id := range th.Statements {
			r.inThread[id] = th
		}
	}
	for _, e := range set.Entities {
		r.labels[e.Slug] = e.Label
	}
	return r
}

// attach builds the result statement of a written one: its evidence, by id
// in order, the first of each id before the rest, without repeats.
func (r *renderer) attach(w Written) Statement {
	st := Statement{Section: w.Section, Text: w.Text, IDs: w.IDs}
	seen := map[string]bool{}
	add := func(e consolidate.Evidence) {
		e = printed(e)
		key := fmt.Sprintf("%s|%d|%d", e.ObjectID, e.QuoteStart, e.QuoteEnd)
		if seen[key] || len(st.Evidence) >= maxQuotesPerStatement {
			return
		}
		seen[key] = true
		st.Evidence = append(st.Evidence, capQuote(e, r.quoteMax))
	}
	for _, id := range w.IDs {
		if s, ok := r.byID[id]; ok && len(s.Evidence) > 0 {
			add(s.Evidence[0])
		}
	}
	for _, id := range w.IDs {
		if s, ok := r.byID[id]; ok {
			for _, e := range s.Evidence[min(1, len(s.Evidence)):] {
				add(e)
			}
		}
	}
	st.Date = r.dateOf(w.IDs)
	for _, id := range w.IDs {
		if th, ok := r.inThread[id]; ok {
			st.Thread = th.ID
			break
		}
	}
	return st
}

// dateOf is the earliest known date of the statements ids name.
func (r *renderer) dateOf(ids []string) string {
	best := ""
	for _, id := range ids {
		if d := r.byID[id].AsOf; d != "" && (best == "" || d < best) {
			best = d
		}
	}
	return best
}

// printed is the passage a quote line shows: the sentence that holds the
// claim's quote when there is one (a clause says little alone), else the
// quote. Either is verbatim, at the offsets it carries.
func printed(e consolidate.Evidence) consolidate.Evidence {
	if e.Context != "" {
		e.Quote, e.QuoteStart, e.QuoteEnd = e.Context, e.ContextStart, e.ContextEnd
	}
	e.Context, e.ContextStart, e.ContextEnd = "", 0, 0
	return e
}

// capQuote bounds a quote to max characters, cutting at a sentence end
// when one falls past the first third, else at a word. The cut quote is a
// prefix of the stored one, so it stays verbatim, and its end offset moves
// to where it stops.
func capQuote(e consolidate.Evidence, max int) consolidate.Evidence {
	q := e.Quote
	if utf8.RuneCountInString(q) <= max {
		return e
	}
	runes := []rune(q)
	cut := max
	end := -1
	for i := max - 1; i >= max/3; i-- {
		if strings.ContainsRune(".!?。؟", runes[i]) {
			end = i + 1
			break
		}
	}
	if end < 0 {
		end = cut
		for i := cut; i > max/3; i-- {
			if runes[i] == ' ' {
				end = i
				break
			}
		}
	}
	e.Quote = strings.TrimSpace(string(runes[:end])) + "…"
	e.QuoteEnd = e.QuoteStart + end
	return e
}

// line is the bullet of one statement with its credits: the statement,
// then each quote with the credit of its own source under it, so a quote
// and its [ref:object#claim] are never apart.
func (r *renderer) line(b *strings.Builder, st Statement, prefix, marker string) {
	text := st.Text
	if prefix != "" {
		text = prefix + " " + text
	}
	if marker != "" {
		text += " " + marker
	}
	fmt.Fprintf(b, "- %s\n", oneLine(text))
	for _, e := range st.Evidence {
		if !r.cited[e.ObjectID] {
			r.cited[e.ObjectID] = true
			r.sources = append(r.sources, e)
		}
		fmt.Fprintf(b, "  > %s\n", oneLine(e.Quote))
		fmt.Fprintf(b, "  %s %s\n", citation.Marker(e.ObjectID, e.ClaimID), r.sourceNote(e))
	}
}

// sourceNote is what follows a credit: the title, the language (by name,
// in the output language) and the date of the source.
func (r *renderer) sourceNote(e consolidate.Evidence) string {
	meta := []string{}
	if name := doclang.LanguageName(r.lang, e.Lang); name != "" {
		meta = append(meta, name)
	}
	if e.AsOf != "" {
		meta = append(meta, e.AsOf)
	}
	note := ""
	if e.Title != "" {
		note = oneLine(e.Title)
	}
	if len(meta) > 0 {
		if note != "" {
			note += " "
		}
		note += "(" + strings.Join(meta, ", ") + ")"
	}
	return note
}

// render writes the document: the sections in spec order, the thread blocks,
// the not-checked line and the sources. unavailable names the groups whose
// call failed.
func (r *renderer) render(statements []Statement, further []consolidate.Evidence, unavailable []string, sel Selection, query string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", oneLine(query))
	body, side := r.splitSides(statements)
	bySection, freeOrder := r.bySection(body)
	if sel.Structure == Conflicts {
		r.threadBlocks(&b, side)
	}
	if r.spec.FreeForm {
		r.freeSections(&b, bySection, freeOrder)
	} else {
		for _, sec := range r.spec.Sections {
			if sts := bySection[sec.ID]; len(sts) > 0 {
				r.section(&b, sec, sts)
			}
		}
	}
	for _, label := range unavailable {
		fmt.Fprintf(&b, "### %s\n\n%s\n\n", oneLine(label), r.fs.Unavailable)
	}
	if sel.Structure != Conflicts && r.spec.ThreadBlock {
		r.threadBlocks(&b, side)
	}
	r.furtherBlock(&b, further)
	if sel.Structure == Conflicts && len(body) == 0 && len(side) == 0 && len(r.set.Threads) == 0 && len(unavailable) == 0 {
		fmt.Fprintf(&b, "## %s\n\n%s\n\n", r.fs.Conflicts, r.fs.NoConflicts)
	}
	r.notChecked(&b)
	r.sourceList(&b)
	return strings.TrimRight(b.String(), "\n") + "\n"
}

// further picks the passages to print after the sections: the first
// evidence of each statement of the pool no written statement states, nor
// a thread block shows; the statements about the question first, those with
// a figure first among them, then by rank; at most limit, one per quote.
// The pool is every statement the structure read, the ones a call had no
// room for included.
func (r *renderer) further(pool []consolidate.Statement, written []Statement, limit int) []consolidate.Evidence {
	if limit <= 0 {
		return nil
	}
	used := map[string]bool{}
	for _, st := range written {
		for _, id := range st.IDs {
			used[id] = true
		}
	}
	for id := range r.inThread {
		used[id] = true
	}
	type cand struct {
		ev       consolidate.Evidence
		onTopic  bool
		figure   bool
		position int
	}
	var cs []cand
	seen := map[string]bool{}
	for pos, s := range pool {
		if used[s.ID] || len(s.Evidence) == 0 {
			continue
		}
		e := printed(s.Evidence[0])
		key := e.ObjectID + "|" + strconv.Itoa(e.QuoteStart)
		if seen[key] {
			continue
		}
		seen[key] = true
		cs = append(cs, cand{ev: capQuote(e, r.quoteMax), onTopic: s.OnTopic, figure: strings.ContainsAny(e.Quote, "0123456789"), position: pos})
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].onTopic != cs[j].onTopic {
			return cs[i].onTopic
		}
		if cs[i].figure != cs[j].figure {
			return cs[i].figure
		}
		return cs[i].position < cs[j].position
	})
	var out []consolidate.Evidence
	for _, c := range cs {
		if len(out) >= limit {
			break
		}
		out = append(out, c.ev)
	}
	return out
}

// furtherBlock prints the passages the writer did not state: each quote
// with the credit of its own source, no words of the model.
func (r *renderer) furtherBlock(b *strings.Builder, further []consolidate.Evidence) {
	if len(further) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", r.fs.More)
	for _, e := range further {
		if !r.cited[e.ObjectID] {
			r.cited[e.ObjectID] = true
			r.sources = append(r.sources, e)
		}
		fmt.Fprintf(b, "- > %s\n  %s %s\n", oneLine(e.Quote), citation.Marker(e.ObjectID, e.ClaimID), r.sourceNote(e))
	}
	b.WriteString("\n")
}

// splitSides separates the statements that state one member of a thread,
// which print in the thread block, from the body.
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

// bySection groups the body by section; a free-form structure keeps the
// writer's labels, in the order it first used them.
func (r *renderer) bySection(body []Statement) (map[string][]Statement, []string) {
	known := map[string]bool{}
	for _, sec := range r.spec.Sections {
		known[sec.ID] = true
	}
	out := map[string][]Statement{}
	var free []string
	for _, st := range body {
		key := st.Section
		if !known[key] {
			if r.spec.FreeForm {
				if _, ok := out[key]; !ok {
					free = append(free, key)
				}
			} else {
				key = r.spec.Sections[len(r.spec.Sections)-1].ID
			}
		}
		out[key] = append(out[key], st)
	}
	return out, free
}

// freeSections prints a free-form structure: the heading of the structure,
// then one subsection per label the writer used, then what had none.
func (r *renderer) freeSections(b *strings.Builder, bySection map[string][]Statement, labels []string) {
	sec := r.spec.Sections[0]
	if len(bySection) == 0 {
		return
	}
	fmt.Fprintf(b, "## %s\n\n", heading(r.fs, sec.Heading))
	emit := func(label string, sts []Statement) {
		fmt.Fprintf(b, "### %s\n\n", oneLine(label))
		for _, st := range orderStatements(sts, sec.Order) {
			r.line(b, st, r.entityPrefix(st), r.marker(st))
		}
		b.WriteString("\n")
	}
	for _, label := range labels {
		emit(label, bySection[label])
	}
	if sts := bySection[sec.ID]; len(sts) > 0 {
		emit(heading(r.fs, sec.Heading), sts)
	}
}

// section prints one fixed section.
func (r *renderer) section(b *strings.Builder, sec SectionSpec, sts []Statement) {
	if h := heading(r.fs, sec.Heading); h != "" && (sec.Heading != headingConflicts || !r.conflictsHeading) {
		fmt.Fprintf(b, "## %s\n\n", h)
		r.conflictsHeading = r.conflictsHeading || sec.Heading == headingConflicts
	}
	sts = orderStatements(sts, sec.Order)
	if sec.Max > 0 && len(sts) > sec.Max {
		sts = sts[:sec.Max]
	}
	if sec.Group == GroupEntity {
		groups := map[string][]Statement{}
		var order []string
		for _, st := range sts {
			k := r.entityOf(st)
			if _, ok := groups[k]; !ok {
				order = append(order, k)
			}
			groups[k] = append(groups[k], st)
		}
		sort.SliceStable(order, func(i, j int) bool { return r.groupRank(order[i]) < r.groupRank(order[j]) })
		for _, k := range order {
			if k != "" {
				fmt.Fprintf(b, "### %s\n\n", r.label(k))
			}
			for _, st := range groups[k] {
				r.line(b, st, "", r.marker(st))
			}
			b.WriteString("\n")
		}
		return
	}
	for _, st := range sts {
		prefix := ""
		if sec.Order == OrderDate && st.Date != "" {
			prefix = "**" + st.Date + "**"
		}
		r.line(b, st, prefix, r.markerIn(sec, st))
	}
	b.WriteString("\n")
}

// markerIn is the marker of a statement printed in sec: a statement of the
// writer's disagreements carries the conflict marker as a thread's does.
func (r *renderer) markerIn(sec SectionSpec, st Statement) string {
	if sec.Heading == headingConflicts {
		return r.fs.ConflictMarker
	}
	return r.marker(st)
}

// marker is the inline conflict marker of a statement that states a member
// of a thread.
func (r *renderer) marker(st Statement) string {
	if st.Thread == "" {
		return ""
	}
	for _, id := range st.IDs {
		if th, ok := r.inThread[id]; ok {
			if th.Kind == consolidate.ThreadUpdate {
				return r.fs.UpdateMarker
			}
			return r.fs.ConflictMarker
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

func (r *renderer) label(slug string) string {
	if l := r.labels[slug]; l != "" {
		return l
	}
	return slug
}

func (r *renderer) groupRank(slug string) int {
	for i, e := range r.set.Entities {
		if e.Slug == slug {
			return i
		}
	}
	if slug == "" {
		return 1 << 20
	}
	return 1 << 10
}

// orderStatements applies a section's order; ties keep the writer's order.
func orderStatements(sts []Statement, order string) []Statement {
	out := append([]Statement(nil), sts...)
	if order == OrderDate {
		sort.SliceStable(out, func(i, j int) bool {
			di, dj := out[i].Date, out[j].Date
			if (di == "") != (dj == "") {
				return di != ""
			}
			return di < dj
		})
	}
	return out
}

// threadBlocks prints every thread of the set whole: both sides of a
// contradiction with their counts, the current state of an update chain
// and what it replaced. Nothing is resolved: the sides print in date order
// and no verdict is written.
func (r *renderer) threadBlocks(b *strings.Builder, side map[string]Statement) {
	var conflicts, updates []consolidate.Thread
	for _, th := range r.set.Threads {
		if th.Kind == consolidate.ThreadUpdate {
			updates = append(updates, th)
		} else {
			conflicts = append(conflicts, th)
		}
	}
	if len(conflicts) > 0 {
		r.conflictsHeading = true
		fmt.Fprintf(b, "## %s\n\n", r.fs.Conflicts)
		for _, th := range conflicts {
			fmt.Fprintf(b, "%s %s:\n\n", r.fs.ConflictMarker, r.fs.Disagree)
			for _, id := range th.Statements {
				r.sideLine(b, id, side, "")
			}
			b.WriteString("\n")
		}
	}
	if len(updates) > 0 {
		fmt.Fprintf(b, "## %s\n\n", r.fs.Updates)
		for _, th := range updates {
			fmt.Fprintf(b, "%s\n\n", r.fs.UpdateMarker)
			for _, id := range th.Statements {
				label := r.fs.Earlier
				if r.byID[id].Role == consolidate.RoleCurrent {
					label = r.fs.Current
				}
				r.sideLine(b, id, side, label+":")
			}
			b.WriteString("\n")
		}
	}
}

// sideLine prints one statement of a thread: the writer's sentence when it
// wrote one for that statement alone, else its quotes only.
func (r *renderer) sideLine(b *strings.Builder, id string, side map[string]Statement, prefix string) {
	s, ok := r.byID[id]
	if !ok {
		return
	}
	st, written := side[id]
	if !written {
		// The writer skipped this side: it prints with its quotes, which are
		// the passage in its own language, and none of the model's words,
		// so a side in another language is never read as the document's.
		st = r.attach(Written{IDs: []string{id}})
	}
	if s.AsOf != "" {
		if prefix == "" {
			prefix = "**" + s.AsOf + "**"
		} else {
			prefix += " **" + s.AsOf + "**"
		}
	}
	n := len(s.Evidence) + s.MoreEvidence
	st.Text = strings.TrimSpace(fmt.Sprintf("%s (%s: %d)", oneLine(st.Text), r.fs.Sources, n))
	r.line(b, st, prefix, "")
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

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// objectMap is the citations' view of the set: every object it cites,
// for citation.ValidateCitations.
func objectMap(set *consolidate.KnowledgeSet) map[string]*storage.KnowledgeObject {
	m := map[string]*storage.KnowledgeObject{}
	for _, s := range set.Statements {
		for _, e := range s.Evidence {
			m[e.ObjectID] = &storage.KnowledgeObject{ID: e.ObjectID}
		}
	}
	return m
}
