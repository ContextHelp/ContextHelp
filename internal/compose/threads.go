package compose

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
)

// pickThreads chooses the threads the document prints: every thread of a
// conflicts document; otherwise the threads a written statement states a
// member of and, unless the structure reads the best statements only, those
// that have a statement about the question. A short answer carries no
// conflict about something else.
func (r *renderer) pickThreads(statements []Statement) []consolidate.Thread {
	cited := map[string]bool{}
	for _, st := range statements {
		for _, id := range st.IDs {
			cited[id] = true
		}
	}
	onPage := map[string]bool{}
	for _, st := range statements {
		for _, e := range st.Evidence {
			onPage[evKey(e)] = true
		}
	}
	var out []consolidate.Thread
	for _, th := range r.set.Threads {
		if !figureDiffer(th.Statements, r.byID) {
			// A link the model made between statements with no figure to
			// differ is, on a small model, more often a duplicate or a
			// complement read as a conflict than a conflict.
			continue
		}
		keep := r.spec.Name == Conflicts
		for _, id := range th.Statements {
			if cited[id] || (!r.spec.CitedThreadsOnly && r.byID[id].OnTopic) {
				keep = true
			}
			for _, e := range r.byID[id].Evidence {
				// A side whose passage the document prints is a side it
				// states, however the writer worded it.
				keep = keep || onPage[evKey(printed(e))]
			}
		}
		if keep {
			out = append(out, th)
		}
	}
	r.shown = out
	return out
}

// threadBlocks prints the shown conflict threads, and the update threads
// unless the document printed them already: both sides of a contradiction
// with their counts, the current state of an update chain and what it
// replaced. Nothing is resolved: the sides print in date order and no
// verdict is written.
func (r *renderer) threadBlocks(b *strings.Builder, side map[string]Statement) {
	var conflicts []consolidate.Thread
	for _, th := range r.shown {
		if th.Kind != consolidate.ThreadUpdate {
			conflicts = append(conflicts, th)
		}
	}
	if len(conflicts) > 0 {
		r.conflictsHeading = true
		fmt.Fprintf(b, "## %s\n\n", r.fs.Conflicts)
		for _, th := range conflicts {
			fmt.Fprintf(b, "%s %s:\n\n", r.fs.ConflictMarker, r.fs.Disagree)
			for _, id := range r.byDate(th.Statements) {
				r.sideLine(b, id, side, "")
			}
			b.WriteString("\n")
		}
	}
	if !r.updatesDone {
		r.updateBlock(b, r.fs.Updates)
	}
}

// byDate lists statement ids oldest first, the undated last.
func (r *renderer) byDate(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.SliceStable(out, func(i, j int) bool {
		di, dj := r.byID[out[i]].AsOf, r.byID[out[j]].AsOf
		if (di == "") != (dj == "") {
			return di != ""
		}
		return di < dj
	})
	return out
}

// updateBlock prints the shown update threads under a heading and reports
// whether there were any: each is the earlier value, the value that
// replaced it, with their dates, sources and quotes.
func (r *renderer) updateBlock(b *strings.Builder, head string) bool {
	var updates []consolidate.Thread
	for _, th := range r.shown {
		if th.Kind == consolidate.ThreadUpdate {
			updates = append(updates, th)
		}
	}
	r.updatesDone = true
	if len(updates) == 0 {
		return false
	}
	r.updatesHeading = true
	fmt.Fprintf(b, "## %s\n\n", head)
	for _, th := range updates {
		fmt.Fprintf(b, "%s\n\n", r.fs.UpdateMarker)
		ids := append([]string(nil), th.Statements...)
		// Earlier first, the current state last: was, then now.
		sort.SliceStable(ids, func(i, j int) bool {
			ci, cj := r.byID[ids[i]].Role == consolidate.RoleCurrent, r.byID[ids[j]].Role == consolidate.RoleCurrent
			if ci != cj {
				return cj
			}
			return r.byID[ids[i]].AsOf < r.byID[ids[j]].AsOf
		})
		for _, id := range ids {
			label := r.fs.Earlier
			if r.byID[id].Role == consolidate.RoleCurrent {
				label = r.fs.Current
			}
			r.sideLine(b, id, nil, label+":")
		}
		b.WriteString("\n")
	}
	return true
}

// sideLine prints one statement of a thread: the writer's sentence when it
// wrote one for that statement alone, else its quotes only; a side whose
// quotes are already on the page prints its words only.
func (r *renderer) sideLine(b *strings.Builder, id string, side map[string]Statement, prefix string) {
	s, ok := r.byID[id]
	if !ok {
		return
	}
	st, written := side[id]
	if !written {
		st = r.attach(Written{IDs: []string{id}})
		// The writer skipped this side: it prints with its quotes, the
		// passage in its own language, so a side in another language is
		// never read as the document's own words.
	}
	if s.AsOf != "" {
		if prefix == "" {
			prefix = "**" + s.AsOf + "**"
		} else {
			prefix += " **" + s.AsOf + "**"
		}
	}
	n := len(s.Evidence) + s.MoreEvidence
	if r.onPage(st) {
		// Its quote is above: here only where it stands in the thread.
		e := st.Evidence[0]
		fmt.Fprintf(b, "- %s\n", oneLine(strings.TrimSpace(prefix+" "+citation.Marker(e.ObjectID, e.ClaimID)+" "+r.sourceNote(e)+fmt.Sprintf(" (%s: %d)", r.fs.Sources, n))))
		return
	}
	st.Text = strings.TrimSpace(fmt.Sprintf("%s (%s: %d)", oneLine(st.Text), r.fs.Sources, n))
	r.line(b, st, prefix, "")
}

// onPage reports whether every quote of a statement is already printed.
func (r *renderer) onPage(st Statement) bool {
	if len(st.Evidence) == 0 {
		return false
	}
	for _, e := range st.Evidence {
		if !r.printed[evKey(e)] {
			return false
		}
	}
	return true
}

// ownWords is a statement of the set in the output language: the
// translation when there is one, the proposition when it is written in it.
func (r *renderer) ownWords(s consolidate.Statement) string {
	switch {
	case s.TextMain != "":
		return s.TextMain
	case s.Lang == r.lang:
		return s.Text
	}
	return ""
}

// minFoldQuoteRunes is the shortest passage worth placing: a title line or
// a date line says nothing alone.
const minFoldQuoteRunes = 30

// fold is a passage of a statement the writer was given and did not state,
// placed into the document as it is.
type fold struct {
	ev   consolidate.Evidence
	text string
	// section is the label of the subsection it belongs to, "" for none.
	section string
	when    string
	whenOK  bool
}

// facet is what the statements written under one label hold, to place a
// passage by.
type facet struct {
	label   string
	figures map[string]bool
	words   map[string]bool
}

// fold picks the passages to place: the first evidence of each statement of
// the pool no written statement states and no printed thread shows, the
// ones about the question first, those with a figure first among them, then
// by rank; at most limit, one per quote. A chronology takes the dated ones
// at their date; a document with subsections puts a passage in the one whose
// statements share a figure or a word with it, else under "also in the
// sources".
func (r *renderer) fold(pool []consolidate.Statement, written []Statement, limit int) []fold {
	if limit <= 0 {
		return nil
	}
	cs := r.foldCandidates(pool, written)
	facets := r.facets(written)
	dated := r.spec.Sections[0].Order == OrderDate
	on := r.onTopicCount()
	var out []fold
	for _, c := range cs {
		if len(out) >= limit {
			break
		}
		if r.spec.OnTopic && on >= minOnTopic && !r.about(c.s) {
			continue
		}
		f := fold{ev: c.ev, text: r.ownWords(c.s)}
		if strings.EqualFold(oneLine(f.text), oneLine(c.ev.Quote)) {
			f.text = ""
		}
		if dated {
			d, ok := eventDate(c.s.Text, []consolidate.Statement{c.s})
			if !ok {
				continue
			}
			f.when, f.whenOK = d.String(), true
		} else {
			f.section = placeIn(facets, r.withoutTopic(contentWords(r.ownWords(c.s))), c.s.Text+" "+c.ev.Quote)
		}
		out = append(out, f)
	}
	return out
}

// onTopicCount is how many statements of the set are about the question.
func (r *renderer) onTopicCount() int {
	n := 0
	for _, s := range r.set.Statements {
		if r.about(s) {
			n++
		}
	}
	return n
}

// foldCand is a passage that could be placed, with what ranks it.
type foldCand struct {
	s        consolidate.Statement
	ev       consolidate.Evidence
	figure   bool
	position int
}

// foldCandidates are the first evidence of each statement of the pool no
// written statement states and no printed thread shows, one per quote, the
// ones about the question first, those with a figure first among them, then
// by rank.
func (r *renderer) foldCandidates(pool []consolidate.Statement, written []Statement) []foldCand {
	used := map[string]bool{}
	quoted := map[string]bool{}
	for _, st := range written {
		for _, id := range st.IDs {
			used[id] = true
		}
		for _, e := range st.Evidence {
			quoted[evKey(e)] = true
		}
	}
	for _, th := range r.shown {
		for _, id := range th.Statements {
			used[id] = true
		}
	}
	var cs []foldCand
	seen := map[string]bool{}
	for pos, s := range pool {
		if used[s.ID] || len(s.Evidence) == 0 {
			continue
		}
		e := printed(s.Evidence[0])
		key := e.ObjectID + "|" + strconv.Itoa(e.QuoteStart)
		if seen[key] || quoted[evKey(e)] || utf8.RuneCountInString(e.Quote) < minFoldQuoteRunes {
			continue
		}
		seen[key] = true
		cs = append(cs, foldCand{s: s, ev: capQuote(e, r.quoteMax), figure: strings.ContainsAny(e.Quote, "0123456789"), position: pos})
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].s.OnTopic != cs[j].s.OnTopic {
			return cs[i].s.OnTopic
		}
		if cs[i].figure != cs[j].figure {
			return cs[i].figure
		}
		return cs[i].position < cs[j].position
	})
	return cs
}

// facets reads the labels of the free section the written statements fill.
func (r *renderer) facets(written []Statement) []facet {
	free, ok := r.spec.freeSection()
	if !ok || free.Align {
		return nil
	}
	var out []facet
	at := map[string]int{}
	for _, st := range written {
		if st.Section == free.ID || st.Section == "" {
			continue
		}
		k := labelKey(st.Section)
		if _, ok := at[k]; !ok {
			if isFixedSection(r.spec, st.Section) {
				continue
			}
			at[k] = len(out)
			out = append(out, facet{label: st.Section, figures: map[string]bool{}, words: map[string]bool{}})
		}
		f := &out[at[k]]
		for d := range digitRuns(st.Text) {
			f.figures[d] = true
		}
		for w := range r.withoutTopic(contentWords(st.Text)) {
			f.words[w] = true
		}
	}
	return out
}

// withoutTopic drops the words that name what the question is about.
func (r *renderer) withoutTopic(words map[string]bool) map[string]bool {
	for w := range words {
		if r.topic[w] {
			delete(words, w)
		}
	}
	return words
}

func isFixedSection(spec Spec, id string) bool {
	for _, s := range spec.Sections {
		if !s.Free && s.ID == id {
			return true
		}
	}
	return false
}

// placeIn names the label a passage belongs under: the facet with the most
// figures and words in common (a figure counts twice), "" when none shares
// any. words are those of the statement in the output language when there is
// one, without the words of the topic itself (every passage holds them);
// figures is the text its figures are read from.
func placeIn(fs []facet, words map[string]bool, figures string) string {
	figs := digitRuns(figures)
	best, bestScore := "", 0
	for _, f := range fs {
		score := 0
		for d := range figs {
			if f.figures[d] {
				score += 2
			}
		}
		for w := range words {
			if f.words[w] {
				score++
			}
		}
		if score > bestScore {
			best, bestScore = f.label, score
		}
	}
	return best
}

// dedupe drops a written statement that repeats an earlier one: nearly the
// same content words, or nothing but quotes the page already holds. A lead
// and the sentences of a comparison cite what other sections cite by
// design, and are kept.
func (r *renderer) dedupe(sts []Statement) []Statement {
	var out []Statement
	var kept []map[string]bool
	quoted := map[string]bool{}
	for _, st := range sts {
		if st.Section == sectionLead || st.Section == sectionDiffers || st.Section == sectionDisagree || st.Section == sectionUpdates || r.spec.Name == Conflicts {
			out = append(out, st)
			kept = append(kept, nil)
			continue
		}
		w := contentWords(st.Text)
		dup := len(st.Evidence) > 0
		for _, e := range st.Evidence {
			dup = dup && quoted[evKey(e)]
		}
		for _, k := range kept {
			if k != nil && len(w) >= 3 && jaccard(w, k) >= 0.7 {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		for _, e := range st.Evidence {
			quoted[evKey(e)] = true
		}
		out = append(out, st)
		kept = append(kept, w)
	}
	return out
}

// minOnTopic is how many statements about the question the set must hold
// for the others to be left out of a document.
const minOnTopic = 3

// relevant drops the written statements the structure does not keep: those
// about something other than what the question names (when the set holds
// enough that are about it), and, for what changed, the facts that did not
// change. The lead, the differences and the relations cite statements
// written already and stay. Each is counted as trimmed.
func (r *renderer) relevant(sts []Statement) []Statement {
	on := r.onTopicCount()
	out := make([]Statement, 0, len(sts))
	for _, st := range sts {
		switch {
		case r.spec.Name == Conflicts && st.Section == sectionDisagree && !figureDiffer(st.IDs, r.byID):
			r.trimmed++
			continue
		case st.Section == sectionLead || st.Section == sectionDiffers || st.Section == sectionDisagree || st.Section == sectionUpdates:
		case r.spec.OnTopic && on >= minOnTopic && !r.aboutTopic(st):
			r.trimmed++
			continue
		case r.spec.KeepChanges && !r.statesChange(st):
			r.trimmed++
			continue
		}
		out = append(out, st)
	}
	return out
}

// aboutTopic reports whether a statement cites one that is about the
// question.
func (r *renderer) aboutTopic(st Statement) bool {
	for _, id := range st.IDs {
		if r.about(r.byID[id]) {
			return true
		}
	}
	return false
}

// statesChange reports whether a statement states a change: it cites a
// member of a thread, or two statements whose figures differ, or it says so
// in one of the words a change is told with.
func (r *renderer) statesChange(st Statement) bool {
	for _, id := range st.IDs {
		if _, ok := r.inThread[id]; ok {
			return true
		}
	}
	if figureDiffer(st.IDs, r.byID) || saysChange(st.Text) {
		return true
	}
	for _, id := range st.IDs {
		if saysChange(r.byID[id].Text) {
			return true
		}
		for _, e := range r.byID[id].Evidence {
			if saysChange(e.Quote) {
				return true
			}
		}
	}
	return false
}

// jaccard is the share of the words two sets have in common.
func jaccard(a, b map[string]bool) float64 {
	in := 0
	for k := range a {
		if b[k] {
			in++
		}
	}
	u := len(a) + len(b) - in
	if u == 0 {
		return 0
	}
	return float64(in) / float64(u)
}
