package compose

import (
	"fmt"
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
	// label the writer gave in a section it may name.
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
	// When is the date a timeline places the statement at, read by code
	// from the passages it states (the model's date is checked against
	// them), else the date of the source.
	When string `json:"when,omitempty"`
	// Evidence are the quotes printed under the statement, verbatim and in
	// the language they were written in, each at its offsets in its
	// object's text.
	Evidence []consolidate.Evidence `json:"evidence"`
	// Thread is set when the statement states a member of a conflict or
	// update thread.
	Thread string `json:"thread,omitempty"`
	// Subject is the subject of a comparison the statement is about (an
	// entity slug), found by code from what it says and cites.
	Subject string `json:"subject,omitempty"`
}

// quoteRunes caps a printed quote.
const defaultQuoteRunes = 300

// defaultQuotes is how many quotes print under a statement when the spec
// does not say.
const defaultQuotes = 3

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
	// printed holds the quotes already on the page, by evidence key.
	printed map[string]bool
	// side labels a quote of a statement of a change: earlier or current.
	side map[string]string
	// said is what the document says under a quote already printed.
	said map[string]string
	// shown are the threads the document prints.
	shown []consolidate.Thread
	// conflictsHeading is true once the conflicts heading is printed;
	// updatesDone once the update threads are.
	conflictsHeading bool
	updatesHeading   bool
	updatesDone      bool
	// trimmed counts the written statements a bound left out.
	trimmed int
	// subjects are the entities a comparison sets side by side.
	subjects []string
	// subjectTokens are the words that name one subject and no other, by
	// subject; objectSubject is the subject each object is about.
	topic         map[string]bool
	subjectTokens map[string]map[string]bool
	objectSubject map[string]string
	// lang is the output language.
	lang string
}

func newRenderer(spec Spec, fs doclang.FixedStrings, lang string, set *consolidate.KnowledgeSet, quoteMax int) *renderer {
	r := &renderer{
		lang: lang, spec: spec, fs: fs, set: set, byID: map[string]consolidate.Statement{}, rank: map[string]int{},
		inThread: map[string]consolidate.Thread{}, labels: map[string]string{}, quoteMax: quoteMax, cited: map[string]bool{},
		printed: map[string]bool{}, side: map[string]string{}, said: map[string]string{},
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
	if spec.Name == Comparison {
		r.subjects = subjectSlugs(set)
		r.indexSubjects()
	}
	r.indexTopic()
	return r
}

// subjectLabels are the names of the subjects of a comparison.
func (r *renderer) subjectLabels() []string {
	out := make([]string, 0, len(r.subjects))
	for _, s := range r.subjects {
		out = append(out, r.label(s))
	}
	return out
}

// evKey identifies a quote on the page.
func evKey(e consolidate.Evidence) string {
	return fmt.Sprintf("%s|%d|%d", e.ObjectID, e.QuoteStart, e.QuoteEnd)
}

// attach builds the result statement of a written one: its evidence, by id
// in order, the first of each id before the rest, without repeats.
func (r *renderer) attach(w Written) Statement {
	st := Statement{Section: w.Section, Text: w.Text, IDs: w.IDs}
	if w.Section != sectionDiffers {
		st.Subject = r.resolveSubject(w)
	}
	limit := r.spec.Quotes
	if limit <= 0 {
		limit = defaultQuotes
	}
	if w.Section == sectionLead || w.Section == sectionDiffers {
		// A lead and a difference restate what is stated below: one quote
		// credits them.
		limit = 1
	}
	ids := r.ordered(w.IDs)
	seen := map[string]bool{}
	add := func(e consolidate.Evidence, id string) {
		e = printed(e)
		key := evKey(e)
		if seen[key] || len(st.Evidence) >= limit {
			return
		}
		seen[key] = true
		st.Evidence = append(st.Evidence, capQuote(e, r.quoteMax))
		if l := r.sideOf(id, ids); l != "" {
			r.side[key] = l
		}
	}
	for _, id := range ids {
		if s, ok := r.byID[id]; ok && len(s.Evidence) > 0 {
			add(s.Evidence[0], id)
		}
	}
	for _, id := range ids {
		if s, ok := r.byID[id]; ok {
			for _, e := range s.Evidence[min(1, len(s.Evidence)):] {
				add(e, id)
			}
		}
	}
	st.Date = r.dateOf(w.IDs)
	st.When = r.resolveWhen(w)
	for _, id := range w.IDs {
		if th, ok := r.inThread[id]; ok {
			st.Thread = th.ID
			break
		}
	}
	return st
}

func (r *renderer) resolveWhen(w Written) string {
	cited := make([]consolidate.Statement, 0, len(w.IDs))
	for _, id := range w.IDs {
		if s, ok := r.byID[id]; ok {
			cited = append(cited, s)
		}
	}
	when := ""
	if d, ok := eventDate(w.Text, cited); ok {
		when = d.String()
	}
	if r.spec.Name == Changes {
		// A change is placed at the date of its new value.
		for _, s := range cited {
			if d, ok := asOfDate(s.AsOf); ok && d.String() > when {
				when = d.String()
			}
		}
	}
	return when
}

// ordered puts the ids of a statement of a change oldest first, so the
// earlier value is read before the new one; other structures keep the
// writer's order.
func (r *renderer) ordered(ids []string) []string {
	if r.spec.Name != Changes || len(ids) < 2 {
		return ids
	}
	out := append([]string(nil), ids...)
	sortStable(out, func(a, b string) bool {
		da, db := r.byID[a].AsOf, r.byID[b].AsOf
		return da != "" && db != "" && da < db
	})
	return out
}

// sideOf labels the quote of one statement of a change when an update
// thread says which it is: the current one, or one it replaced.
func (r *renderer) sideOf(id string, ids []string) string {
	if r.spec.Name != Changes || len(ids) < 2 {
		return ""
	}
	switch r.byID[id].Role {
	case consolidate.RoleCurrent:
		return r.fs.Current
	case consolidate.RoleSuperseded:
		return r.fs.Earlier
	}
	return ""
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
		if _, ok := r.said[evKey(e)]; !ok {
			r.said[evKey(e)] = st.Text
		}
		r.quote(b, e, "  ")
	}
}

// creditWithNote formats the citation marker, optional playback timestamp
// anchor ([MM:SS] or [HH:MM:SS]), and source note for one evidence line.
func creditWithNote(e consolidate.Evidence, note string) string {
	marker := citation.Marker(e.ObjectID, e.ClaimID)
	if e.Timestamp != "" {
		if note != "" {
			return marker + " " + e.Timestamp + " " + note
		}
		return marker + " " + e.Timestamp
	}
	return marker + " " + note
}

// quote prints one quote with the credit of its source under it.
func (r *renderer) quote(b *strings.Builder, e consolidate.Evidence, indent string) {
	if !r.cited[e.ObjectID] {
		r.cited[e.ObjectID] = true
		r.sources = append(r.sources, e)
	}
	r.printed[evKey(e)] = true
	note := r.sourceNote(e)
	if l := r.side[evKey(e)]; l != "" {
		note = l + ": " + note
	}
	fmt.Fprintf(b, "%s> %s\n%s%s\n", indent, oneLine(e.Quote), indent, creditWithNote(e, note))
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

// sortStable sorts s by less, keeping the order of equal elements.
func sortStable(s []string, less func(a, b string) bool) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && less(s[j], s[j-1]); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
