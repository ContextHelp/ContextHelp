package compose

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// Generator is the text model the writer calls.
type Generator interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

// Limits bound a composition. A zero field takes its default (ADR-087
// section 5).
type Limits struct {
	// MaxCalls caps the model calls of one request, retries included.
	// Default 10.
	MaxCalls int
	// MaxGroups caps the group calls of a hierarchical request; one more
	// call writes the lead. Default 8.
	MaxGroups int
	// Parallel is how many group calls run at once. Default 2.
	Parallel int
	// InputTokens caps the estimated input tokens of one call. Default
	// 6000, for local models.
	InputTokens int
	// FlatMax is the most statements one call is given. Default 60.
	FlatMax int
	// CallTimeout bounds one call: a provider that ignores the output cap
	// is cut off by the clock. Default 3 minutes.
	CallTimeout time.Duration
	// QuoteRunes caps a printed quote. Default 300.
	QuoteRunes int
}

// WithDefaults fills the zero fields.
func (l Limits) WithDefaults() Limits {
	if l.MaxCalls <= 0 {
		l.MaxCalls = 10
	}
	if l.MaxGroups <= 0 {
		l.MaxGroups = 8
	}
	if l.Parallel <= 0 {
		l.Parallel = 2
	}
	if l.InputTokens <= 0 {
		l.InputTokens = 6000
	}
	if l.FlatMax <= 0 {
		l.FlatMax = 60
	}
	if l.CallTimeout <= 0 {
		l.CallTimeout = 3 * time.Minute
	}
	if l.QuoteRunes <= 0 {
		l.QuoteRunes = defaultQuoteRunes
	}
	return l
}

// Warnings a result may carry.
const (
	WarnLanguageMismatch = "language_mismatch"
	WarnNotWritten       = "statements_not_written"
	WarnDropped          = "statements_dropped"
	WarnEmptySet         = "empty_set"
	WarnCallCap          = "call_cap_reached"
	WarnTrimmed          = "statements_trimmed"
)

// Input is one composition.
type Input struct {
	Query string
	// Language is the output language, a doclang code.
	Language  string
	Selection Selection
	// Set is the knowledge set to write from, every page read.
	Set    *consolidate.KnowledgeSet
	Limits Limits
}

// Result is a composed document.
type Result struct {
	Query     string    `json:"query"`
	Language  string    `json:"language"`
	Selection Selection `json:"selection"`
	// Text is the document, rendered.
	Text string `json:"text"`
	// Statements are the written statements with their credits.
	Statements []Statement `json:"statements"`
	// Threads are the contradictions and updates of the set, whole.
	Threads []consolidate.Thread `json:"threads,omitempty"`
	// Dropped counts written statements that cited no statement of the
	// set; they are not in the document.
	Dropped int `json:"dropped"`
	// NotWritten counts statements of the set no call had room for.
	NotWritten int `json:"not_written,omitempty"`
	// Trimmed counts the written statements the bounds of a section left
	// out of the document (too many aspects, too many for one).
	Trimmed int `json:"trimmed,omitempty"`
	// Calls is the model calls made, retries included.
	Calls int `json:"calls"`
	// Further are the passages of statements the writer was given and did
	// not write, printed as they are after the sections.
	Further []consolidate.Evidence `json:"further,omitempty"`
	// Unavailable lists the groups whose call failed, Failures why.
	Unavailable []string `json:"unavailable,omitempty"`
	Failures    []string `json:"failures,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
	// Coverage is the knowledge set's.
	Coverage consolidate.Coverage `json:"coverage"`
	// Hierarchical is true when the set was written group by group.
	Hierarchical bool `json:"hierarchical,omitempty"`
}

// Plan says what a composition would do, without calling a model.
type Plan struct {
	Selection    Selection `json:"selection"`
	Language     string    `json:"language"`
	Entities     []string  `json:"entities"`
	Statements   int       `json:"statements"`
	Threads      int       `json:"threads"`
	Hierarchical bool      `json:"hierarchical"`
	// Groups names the parts a hierarchical request writes.
	Groups []string `json:"groups,omitempty"`
	// Calls is the model calls the request makes at most, retries aside.
	Calls int `json:"calls"`
	// InputTokens is the estimated input tokens of all calls.
	InputTokens int `json:"input_tokens"`
}

// group is one writer call's share of the set.
type group struct {
	label string
	items []item
}

// plan partitions the set. A set that fits one call is written flat; a fat
// topic is partitioned by entity (or by date, for the structures that order
// by it) into at most MaxGroups groups, threads kept whole.
func partition(spec Spec, set *consolidate.KnowledgeSet, lim Limits, glossary map[string]string, query, lang string) (groups []group, hierarchical bool, notWritten int) {
	pool := pickPool(spec, set)
	number := func(sts []consolidate.Statement) []item {
		out := make([]item, len(sts))
		for i, s := range sts {
			out[i] = item{n: i + 1, stmt: s}
		}
		return out
	}
	if !spec.Fat {
		// A structure that reads the best statements only: the top ones,
		// threads whole, whatever the size of the set.
		trimmed := fitGroup(spec, keepThreads(pool, min(spec.Feed, lim.FlatMax)), lim, lim.FlatMax, glossary, query, lang)
		return []group{{items: number(trimmed)}}, false, 0
	}
	feed := lim.FlatMax
	if len(pool) <= feed && fits(spec, pool, lim, glossary, query, lang) {
		return []group{{items: number(pool)}}, false, 0
	}
	// Hierarchical: a fat topic, or a flat call that would not fit.
	byKey := map[string][]consolidate.Statement{}
	var keys []string
	for _, s := range pool {
		k := groupKey(spec, set, s)
		if _, ok := byKey[k]; !ok {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], s)
	}
	if spec.Sections[0].Order == OrderDate {
		sort.Strings(keys)
	}
	if len(keys) > lim.MaxGroups {
		sizes := map[string]int{}
		for _, k := range keys {
			sizes[k] = len(byKey[k])
		}
		kept := append([]string(nil), keys...)
		sort.SliceStable(kept, func(i, j int) bool { return sizes[kept[i]] > sizes[kept[j]] })
		kept = kept[:lim.MaxGroups-1]
		keep := map[string]bool{}
		for _, k := range kept {
			keep[k] = true
		}
		var rest []consolidate.Statement
		var ordered []string
		for _, k := range keys {
			if keep[k] {
				ordered = append(ordered, k)
			} else {
				rest = append(rest, byKey[k]...)
			}
		}
		byKey["other"] = append(byKey["other"], rest...)
		keys = append(append([]string(nil), ordered...), "other")
	}
	for _, k := range keys {
		sts := byKey[k]
		trimmed := fitGroup(spec, sts, lim, feed, glossary, query, lang)
		notWritten += len(sts) - len(trimmed)
		groups = append(groups, group{label: groupLabel(set, k), items: number(trimmed)})
	}
	return groups, true, notWritten
}

// pickPool is the statements a structure reads: all of them, the kinds it
// prefers first (a decision log reads decisions before facts). The
// conflicts structure reads the members of every thread and the open
// questions, nothing else.
func pickPool(spec Spec, set *consolidate.KnowledgeSet) []consolidate.Statement {
	all := onTopicFirst(set.Statements)
	if spec.Name == Comparison {
		all = balanceSubjects(all, set)
	}
	if len(spec.Prefer) == 0 {
		return all
	}
	var first, rest []consolidate.Statement
	for _, s := range all {
		if contains(spec.Prefer, s.Kind) || s.Thread != "" {
			first = append(first, s)
		} else {
			rest = append(rest, s)
		}
	}
	return append(first, rest...)
}

// balanceSubjects interleaves the statements of a comparison by subject (the
// entities the question names), each in its own order, so a cut keeps every
// subject: a comparison fed the ranking alone can hold one subject only.
func balanceSubjects(sts []consolidate.Statement, set *consolidate.KnowledgeSet) []consolidate.Statement {
	subj := subjectSlugs(set)
	if len(subj) < 2 {
		return sts
	}
	lanes := make([][]consolidate.Statement, len(subj)+1)
	for _, s := range sts {
		lane := len(subj)
		for i, slug := range subj {
			if slices.Contains(s.Entities, slug) {
				lane = i
				break
			}
		}
		lanes[lane] = append(lanes[lane], s)
	}
	out := make([]consolidate.Statement, 0, len(sts))
	for len(out) < len(sts) {
		for i := range lanes {
			if len(lanes[i]) > 0 {
				out = append(out, lanes[i][0])
				lanes[i] = lanes[i][1:]
			}
		}
	}
	return out
}

// maxSubjects bounds the subjects a comparison sets side by side.
const maxSubjects = 4

// subjectSlugs are the entities a comparison is about: those the question
// names, in the set's order.
func subjectSlugs(set *consolidate.KnowledgeSet) []string {
	var out []string
	var names []map[string]bool
	for _, e := range set.Entities {
		if !e.Linked || len(out) >= maxSubjects {
			continue
		}
		toks := nameTokens(e.Label)
		alias := false
		for _, n := range names {
			// The same thing under two entities ("Notre-Dame de Paris" and
			// "La cathédrale Notre-Dame de Paris"): one subject, not two.
			alias = alias || (len(toks) > 0 && (subsetOf(toks, n) || subsetOf(n, toks)))
		}
		if !alias {
			out = append(out, e.Slug)
			names = append(names, toks)
		}
	}
	return out
}

// subsetOf reports whether every word of a is a word of b.
func subsetOf(a, b map[string]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// onTopicFirst reads the statements about the question first: those of
// objects that mention an entity the query names, and the members of a
// thread one of them belongs to, in the set's order, then the rest. A
// writer that must cut reads the neighbours of the topic last, and a
// document about a tower does not lead with the Games its city hosted;
// nothing is dropped here, since a fact about the topic may come from an
// object that names it no more than once.
func onTopicFirst(sts []consolidate.Statement) []consolidate.Statement {
	threads := map[string]bool{}
	for _, s := range sts {
		if s.OnTopic && s.Thread != "" {
			threads[s.Thread] = true
		}
	}
	first := make([]consolidate.Statement, 0, len(sts))
	var rest []consolidate.Statement
	for _, s := range sts {
		if s.OnTopic || (s.Thread != "" && threads[s.Thread]) {
			first = append(first, s)
		} else {
			rest = append(rest, s)
		}
	}
	return append(first, rest...)
}

// groupKey says which group a statement belongs to: its first entity of
// the set, or its year for a structure ordered by date.
func groupKey(spec Spec, set *consolidate.KnowledgeSet, s consolidate.Statement) string {
	if spec.Sections[0].Order == OrderDate {
		if len(s.AsOf) >= 4 {
			y := s.AsOf[:4]
			if len(y) == 4 {
				return y[:3] + "0s"
			}
		}
		return "~undated"
	}
	for _, e := range set.Entities {
		for _, x := range s.Entities {
			if x == e.Slug {
				return e.Slug
			}
		}
	}
	return "other"
}

func groupLabel(set *consolidate.KnowledgeSet, key string) string {
	for _, e := range set.Entities {
		if e.Slug == key {
			return e.Label
		}
	}
	return strings.TrimPrefix(key, "~")
}

// fits reports whether a flat call over pool stays under the input cap.
func fits(spec Spec, pool []consolidate.Statement, lim Limits, glossary map[string]string, query, lang string) bool {
	items := make([]item, len(pool))
	for i, s := range pool {
		items[i] = item{n: i + 1, stmt: s}
	}
	p := writerPrompt(promptInput{Query: query, Language: lang, Spec: spec, Sections: spec.Sections, Items: items, Glossary: glossary, Max: 30})
	return estimateTokens(p) <= lim.InputTokens
}

// fitGroup trims a group to what one call takes: threads whole first, then
// by rank, under the statement and token caps.
func fitGroup(spec Spec, sts []consolidate.Statement, lim Limits, feed int, glossary map[string]string, query, lang string) []consolidate.Statement {
	out := append([]consolidate.Statement(nil), sts...)
	if len(out) > feed {
		out = keepThreads(out, feed)
	}
	for len(out) > 1 && !fits(spec, out, lim, glossary, query, lang) {
		out = keepThreads(out, len(out)-1)
	}
	return out
}

// keepThreads keeps n statements by rank, adding the members of any thread
// that a kept statement belongs to: a thread is never split.
func keepThreads(sts []consolidate.Statement, n int) []consolidate.Statement {
	keep := map[string]bool{}
	threads := map[string]bool{}
	for i, s := range sts {
		if i < n {
			keep[s.ID] = true
			if s.Thread != "" {
				threads[s.Thread] = true
			}
		}
	}
	var out []consolidate.Statement
	for _, s := range sts {
		if keep[s.ID] || (s.Thread != "" && threads[s.Thread]) {
			out = append(out, s)
		}
	}
	return out
}

// withFedThreads is the set with the threads of the statements the writer
// is given: a thread with one member among them is returned whole (the
// partition keeps its members together), one with none is left out, so a
// document about a tower does not carry a conflict about the Games.
func withFedThreads(set *consolidate.KnowledgeSet, groups []group) *consolidate.KnowledgeSet {
	fed := map[string]bool{}
	for _, g := range groups {
		for _, it := range g.items {
			fed[it.stmt.ID] = true
		}
	}
	out := *set
	out.Threads = nil
	for _, th := range set.Threads {
		for _, id := range th.Statements {
			if fed[id] {
				out.Threads = append(out.Threads, th)
				break
			}
		}
	}
	return &out
}

// Describe plans the composition without calling a model.
func Describe(in Input) Plan {
	lim := in.Limits.WithDefaults()
	spec, _ := SpecOf(in.Selection.Structure)
	glossary := glossaryOf(in.Set)
	groups, hier, _ := partition(spec, in.Set, lim, glossary, in.Query, in.Language)
	p := Plan{Selection: in.Selection, Language: in.Language, Statements: len(in.Set.Statements), Threads: len(withFedThreads(in.Set, groups).Threads), Hierarchical: hier}
	for _, e := range in.Set.Entities {
		p.Entities = append(p.Entities, e.Label)
	}
	for _, g := range groups {
		if g.label != "" {
			p.Groups = append(p.Groups, g.label)
		}
		p.InputTokens += estimateTokens(writerPrompt(promptInput{Query: in.Query, Language: in.Language, Spec: spec, Sections: spec.Sections, Items: g.items, Glossary: glossary, Max: 30}))
	}
	p.Calls = len(groups)
	if hier && hasLead(spec) {
		p.Calls++
	}
	return p
}

func hasLead(spec Spec) bool {
	for _, s := range spec.Sections {
		if s.ID == sectionLead {
			return true
		}
	}
	return false
}

func glossaryOf(set *consolidate.KnowledgeSet) map[string]string {
	g := map[string]string{}
	for _, e := range set.Entities {
		if e.Label != "" && e.Label != e.Slug {
			g[e.Slug] = e.Label
		}
	}
	return g
}

// ErrNoWriter is returned when the structure needs a model and none is
// given.
var ErrNoWriter = errors.New("compose: no writer model")

// The IDs of the sections code asks a call of its own for.
const (
	sectionLead    = "lead"
	sectionDiffers = "differs"
)

// maxIDsPerStatement bounds the statements one written statement may cite:
// a model that cites many cites loosely, and each id prints its quotes.
const maxIDsPerStatement = 4

// callBudget counts the model calls of a request against the cap.
type callBudget struct {
	max int
	n   atomic.Int64
}

func (c *callBudget) take() bool {
	for {
		cur := c.n.Load()
		if int(cur) >= c.max {
			return false
		}
		if c.n.CompareAndSwap(cur, cur+1) {
			return true
		}
	}
}

// Run composes the document: it picks no model, it calls gen, and every
// quote and credit in the text comes from the set.
func Run(ctx context.Context, gen Generator, in Input) (*Result, error) {
	spec, ok := SpecOf(in.Selection.Structure)
	if !ok {
		return nil, fmt.Errorf("compose: unknown structure %q", in.Selection.Structure)
	}
	fs, ok := doclang.FixedStringsFor(in.Language)
	if !ok {
		return nil, fmt.Errorf("compose: unsupported language %q", in.Language)
	}
	lim := in.Limits.WithDefaults()
	res := &Result{Query: in.Query, Language: in.Language, Selection: in.Selection, Coverage: in.Set.Coverage}
	if len(in.Set.Statements) == 0 {
		rd := newRenderer(spec, fs, in.Language, in.Set, lim.QuoteRunes)
		res.Warnings = append(res.Warnings, WarnEmptySet)
		res.Text = rd.render(nil, nil, nil, in.Selection, in.Query)
		return res, nil
	}
	if gen == nil {
		return nil, ErrNoWriter
	}
	glossary := glossaryOf(in.Set)
	groups, hier, notWritten := partition(spec, in.Set, lim, glossary, in.Query, in.Language)
	res.Hierarchical, res.NotWritten = hier, notWritten
	// The threads of what the writer was given are the ones the document
	// may show, whole.
	set := withFedThreads(in.Set, groups)
	rd := newRenderer(spec, fs, in.Language, set, lim.QuoteRunes)
	budget := &callBudget{max: lim.MaxCalls}
	w := &writer{gen: gen, lim: lim, lang: in.Language, query: in.Query, spec: spec, glossary: glossary, budget: budget, subjects: rd.subjectLabels(), fs: fs}

	var written []Written
	var err error
	if hier {
		written, err = w.writeGroups(ctx, groups, res)
	} else {
		written, err = w.writeFlat(ctx, groups[0], set, fs, res)
		written = w.withDerived(ctx, written, res)
	}
	if err != nil {
		return nil, err
	}
	if spec.Relations && len(written) > 0 {
		written = append(written, w.relations(ctx, groups)...)
	}
	if int(budget.n.Load()) >= lim.MaxCalls {
		res.Warnings = append(res.Warnings, WarnCallCap)
	}
	statements := make([]Statement, 0, len(written))
	for _, wr := range written {
		statements = append(statements, rd.attach(wr))
	}
	statements = rd.dedupe(statements)
	statements = rd.relevant(statements)
	res.Statements = statements
	res.Threads = rd.pickThreads(statements)
	folds := rd.fold(pickPool(spec, in.Set), statements, spec.Fold)
	for _, f := range folds {
		res.Further = append(res.Further, f.ev)
	}
	res.Calls = int(budget.n.Load())
	if res.Dropped > 0 {
		res.Warnings = append(res.Warnings, WarnDropped)
	}
	if res.NotWritten > 0 {
		res.Warnings = append(res.Warnings, WarnNotWritten)
	}
	res.Text = rd.render(statements, folds, res.Unavailable, in.Selection, in.Query)
	if res.Trimmed = rd.trimmed; res.Trimmed > 0 {
		res.Warnings = append(res.Warnings, WarnTrimmed)
	}
	if errs := citation.ValidateCitations(citation.ParseCitations(res.Text), objectMap(in.Set)); len(errs) > 0 {
		return nil, fmt.Errorf("compose: a credit names an object outside the set: %w", errs[0])
	}
	return res, nil
}

// withDerived adds the sections a flat call did not write and a document
// needs: a brief opens with a lead, a comparison ends with what differs,
// each written from the statements that are written, as a fat topic's lead is.
func (w *writer) withDerived(ctx context.Context, written []Written, res *Result) []Written {
	if len(written) == 0 {
		return written
	}
	has := func(id string) bool {
		for _, wr := range written {
			if wr.Section == id {
				return true
			}
		}
		return false
	}
	for _, sec := range w.spec.Sections {
		var got []Written
		var ok bool
		switch {
		case sec.ID == sectionLead && !has(sectionLead):
			got, ok = w.lead(ctx, written)
			written = append(append([]Written(nil), got...), written...)
		case sec.ID == sectionDiffers && !has(sectionDiffers):
			got, ok = w.differs(ctx, written)
			written = append(written, got...)
		default:
			continue
		}
		if !ok {
			res.Failures = append(res.Failures, sec.ID+": the call failed")
		}
	}
	return written
}

// writeFlat writes a set that fits one call. A call that fails fails the
// request unless threads are there to show: they print from stored data, so
// the document still carries every contradiction and says the rest could
// not be written.
func (w *writer) writeFlat(ctx context.Context, g group, set *consolidate.KnowledgeSet, fs doclang.FixedStrings, res *Result) ([]Written, error) {
	out, err := w.call(ctx, g, w.spec.Sections, "", false)
	switch {
	case err != nil && len(set.Threads) == 0:
		return nil, fmt.Errorf("compose: the writer failed: %w", err)
	case err != nil:
		label := w.spec.Name
		for _, sec := range w.spec.Sections {
			if h := heading(fs, sec.Heading); h != "" {
				label = h
			}
		}
		res.Unavailable = append(res.Unavailable, label)
		res.Failures = append(res.Failures, label+": "+err.Error())
		return nil, nil //nolint:nilerr // the failure is reported in the result; the threads still print
	}
	res.Dropped = out.dropped
	if out.mismatch {
		res.Warnings = append(res.Warnings, WarnLanguageMismatch)
	}
	return out.written, nil
}

// writeGroups writes a fat topic: one call per group, Parallel at a time,
// then one call for the lead. A failed group is reported unavailable; the
// request fails only when every group did.
func (w *writer) writeGroups(ctx context.Context, groups []group, res *Result) ([]Written, error) {
	results := make([]callOut, len(groups))
	errs := make([]error, len(groups))
	sem := make(chan struct{}, w.lim.Parallel)
	var wg sync.WaitGroup
	for i := range groups {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			// A group is written on its own goroutine, where the HTTP
			// recoverer does not reach: a panic there is that group's
			// failure, not the daemon's.
			defer func() {
				if p := recover(); p != nil {
					errs[i] = fmt.Errorf("the group failed: %v", p)
				}
			}()
			results[i], errs[i] = w.call(ctx, groups[i], groupSections(w.spec), groups[i].label, false)
		}()
	}
	wg.Wait()
	var written []Written
	mismatch := false
	for i, g := range groups {
		if errs[i] != nil {
			res.Unavailable = append(res.Unavailable, g.label)
			res.Failures = append(res.Failures, g.label+": "+errs[i].Error())
			continue
		}
		written = append(written, results[i].written...)
		res.Dropped += results[i].dropped
		mismatch = mismatch || results[i].mismatch
	}
	if hasLead(w.spec) && len(written) > 0 {
		if lead, ok := w.lead(ctx, written); ok {
			written = append(lead, written...)
		} else {
			res.Unavailable = append(res.Unavailable, sectionLead)
			res.Failures = append(res.Failures, sectionLead+": the lead call failed")
		}
	}
	if mismatch {
		res.Warnings = append(res.Warnings, WarnLanguageMismatch)
	}
	if len(written) == 0 {
		return nil, fmt.Errorf("compose: the writer failed on every group")
	}
	return written, nil
}

// groupSections are the sections a group call may write: the lead is
// written by its own call in a hierarchical request.
func groupSections(spec Spec) []SectionSpec {
	var out []SectionSpec
	for _, s := range spec.Sections {
		if s.ID != sectionLead {
			out = append(out, s)
		}
	}
	return out
}

// writer makes the model calls of one request.
type writer struct {
	gen      Generator
	lim      Limits
	lang     string
	query    string
	spec     Spec
	glossary map[string]string
	budget   *callBudget
	// subjects are the names of the things a comparison sets side by side;
	// fs holds the words the renderer's markers use.
	subjects []string
	fs       doclang.FixedStrings
}

type callOut struct {
	written  []Written
	dropped  int
	mismatch bool
}

// call asks the model once for a group, and once more when the statements
// are not in the output language.
func (w *writer) call(ctx context.Context, g group, sections []SectionSpec, focus string, lead bool) (callOut, error) {
	max := w.maxStatements(len(g.items))
	pi := w.promptFor(sections, g.items, max, focus, lead)
	var out callOut
	for attempt := 0; attempt < 2; attempt++ {
		if !w.budget.take() {
			if attempt == 0 {
				return out, errors.New("call cap reached")
			}
			out.mismatch = true
			return out, nil
		}
		pi.Retry = attempt == 1
		got, dropped, err := w.once(ctx, pi, g.items)
		if err != nil {
			if attempt == 0 {
				return out, err
			}
			out.mismatch = true // the first answer stands, in the wrong language
			return out, nil
		}
		out.written, out.dropped = got, dropped
		if matchesLanguage(got, w.lang) {
			out.mismatch = false
			return out, nil
		}
		out.mismatch = true
	}
	return out, nil
}

// promptFor is the prompt input of one call.
func (w *writer) promptFor(sections []SectionSpec, items []item, max int, focus string, lead bool) promptInput {
	return promptInput{Query: w.query, Language: w.lang, Spec: w.spec, Sections: sections, Items: items, Glossary: w.glossary,
		Max: max, Focus: focus, Lead: lead, Subjects: w.subjects, Disagree: w.fs.Disagree, Updated: w.fs.UpdateMarker}
}

// maxStatements is how many statements a call may write: as many as its
// sections hold, and no more than the statements it was given.
func (w *writer) maxStatements(items int) int {
	total, bounded := 0, true
	for _, s := range w.spec.Sections {
		if s.Max > 0 {
			total += s.Max
		} else {
			bounded = false
		}
	}
	if bounded && total > 0 {
		return total
	}
	limit := 30
	if w.spec.Write > 0 {
		limit = w.spec.Write
	}
	return max(min(items, limit), 3)
}

// once makes one model call under its own deadline and reads the reply.
func (w *writer) once(ctx context.Context, pi promptInput, items []item) ([]Written, int, error) {
	cctx, cancel := context.WithTimeout(ctx, w.lim.CallTimeout)
	defer cancel()
	reply, err := w.gen.Generate(cctx, writerPrompt(pi))
	if err != nil {
		return nil, 0, err
	}
	raws, err := parseReply(reply)
	if err != nil {
		if pi.Relations && strings.TrimSpace(stripFenceIf(reply)) == "[]" {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	var out []Written
	dropped := 0
	for _, r := range raws {
		var ids []string
		seen := map[string]bool{}
		for _, n := range r.Nums {
			if n < 1 || n > len(items) || len(ids) >= maxIDsPerStatement {
				continue
			}
			id := items[n-1].stmt.ID
			if seen[id] || (!pi.Derived && !idAgrees(cleanStatement(r.Text), items[n-1].stmt, w.lang)) {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if len(ids) == 0 {
			dropped++ // no valid evidence: the statement is not printed
			continue
		}
		out = append(out, Written{Section: normalizeSection(w.spec, r.Section), Text: cleanStatement(r.Text), IDs: ids})
	}
	if len(out) == 0 && !pi.Relations {
		return nil, dropped, errors.New("the reply holds no statement with a valid id")
	}
	return out, dropped, nil
}

// stripFenceIf reads a reply without its code fence, if it has one.
func stripFenceIf(s string) string {
	if strings.Contains(s, "```") {
		return stripFence(s)
	}
	return strings.TrimSpace(s)
}

// maxRelationItems is how many statements the relation call reads.
const maxRelationItems = 40

// relations asks the writer which of the statements it was given disagree
// or replace one another, in a call of its own over the best of them, the
// ones about the question and with a figure first. What it answers is kept
// only when two of the statements it cites each hold a figure the other
// lacks: the check the claim linker applies to its own pairs.
func (w *writer) relations(ctx context.Context, groups []group) []Written {
	var cands []item
	for _, g := range groups {
		cands = append(cands, g.items...)
	}
	sort.SliceStable(cands, func(i, j int) bool {
		ci, cj := relationRank(cands[i].stmt), relationRank(cands[j].stmt)
		return ci > cj
	})
	if len(cands) > maxRelationItems {
		cands = cands[:maxRelationItems]
	}
	if len(cands) < 2 || !w.budget.take() {
		return nil
	}
	items := make([]item, len(cands))
	for i, c := range cands {
		items[i] = item{n: i + 1, stmt: c.stmt}
	}
	rw := *w
	rw.spec = Spec{Name: w.spec.Name, Intent: w.spec.Intent, Sections: relationSections}
	pi := rw.promptFor(relationSections, items, 6, "", false)
	pi.Relations = true
	got, _, err := rw.once(ctx, pi, items)
	if err != nil {
		return nil
	}
	byID := map[string]consolidate.Statement{}
	for _, it := range items {
		byID[it.stmt.ID] = it.stmt
	}
	var out []Written
	for _, wr := range got {
		if figureDiffer(wr.IDs, byID) {
			out = append(out, wr)
		}
	}
	return out
}

// relationRank orders the statements the relation call reads: about the
// question, then with a figure.
func relationRank(s consolidate.Statement) int {
	n := 0
	if s.OnTopic {
		n += 2
	}
	if len(digitRuns(s.Text)) > 0 {
		n++
	}
	return n
}

// figureDiffer reports whether two of the statements hold a figure the other
// lacks: a relation between statements with no figure to differ is a guess.
func figureDiffer(ids []string, byID map[string]consolidate.Statement) bool {
	figs := func(s consolidate.Statement) map[string]bool {
		out := digitRuns(s.Text)
		for _, e := range s.Evidence {
			for k := range digitRuns(e.Quote) {
				out[k] = true
			}
		}
		return out
	}
	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			a, b := figs(byID[ids[i]]), figs(byID[ids[j]])
			if hasOutside(a, b) && hasOutside(b, a) {
				return true
			}
		}
	}
	return false
}

// hasOutside reports whether a holds a figure b does not.
func hasOutside(a, b map[string]bool) bool {
	for k := range a {
		if !b[k] {
			return true
		}
	}
	return false
}

// idAgrees reports whether a written statement and the statement it cites
// can be about the same thing: their figures agree, and a cited statement
// in the output language shares a word with it. A model that cites by the
// wrong number is not told by the credits, which print true quotes under
// a sentence they do not support.
func idAgrees(written string, cited consolidate.Statement, lang string) bool {
	return figuresAgree(written, cited) && wordsAgree(written, cited, lang)
}

// wordsAgree: a statement in the output language that the written one
// restates shares a content word (four letters or more, accents folded)
// with it, a name at least. Across languages words are not compared.
func wordsAgree(written string, cited consolidate.Statement, lang string) bool {
	if cited.Lang != lang {
		return true
	}
	w, c := contentWords(written), contentWords(cited.Text)
	if len(w) == 0 || len(c) == 0 {
		return true
	}
	for k := range w {
		if c[k] {
			return true
		}
	}
	return false
}

// contentWords are the words of s of four letters or more that are not
// function words, folded to lower case without accents.
func contentWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(entitylabel.Norm(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if utf8.RuneCountInString(w) >= 4 && !doclang.IsFunctionWord(w) {
			out[w] = true
		}
	}
	return out
}

// figuresAgree is a cheap check that a written statement and the
// statement it cites speak of the same thing: when both hold figures
// (digit runs: years, amounts), they must share one. A model that cites by
// the wrong number writes 1200 under a statement about 2024; the credit
// would print a quote that does not say what the sentence says.
func figuresAgree(written string, cited consolidate.Statement) bool {
	w := digitRuns(written)
	if len(w) == 0 {
		return true
	}
	c := digitRuns(cited.Text)
	for _, e := range cited.Evidence {
		for k := range digitRuns(e.Quote) {
			c[k] = true
		}
	}
	if len(c) == 0 {
		return true
	}
	for k := range w {
		if c[k] {
			return true
		}
	}
	return false
}

var digitRunRE = regexp.MustCompile(`\d+(?:[ .,\x{00a0}\x{202f}]\d{3})*(?:[.,]\d+)?`)

// digitRuns are the figures of a text with their separators dropped, so
// "1 436" and "1,436" are one figure.
func digitRuns(s string) map[string]bool {
	out := map[string]bool{}
	for _, m := range digitRunRE.FindAllString(s, -1) {
		d := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, m)
		out[d] = true
	}
	return out
}

// normalizeSection maps the writer's section to a spec section: a known ID
// in any case; a label the writer gave when the spec lets it name a section;
// the last section otherwise.
func normalizeSection(spec Spec, got string) string {
	low := strings.ToLower(strings.TrimSpace(got))
	for _, s := range spec.Sections {
		if !s.Free && strings.ToLower(s.ID) == low {
			return s.ID
		}
	}
	if free, ok := spec.freeSection(); ok && strings.TrimSpace(got) != "" {
		if strings.EqualFold(strings.TrimSpace(got), free.ID) {
			return free.ID
		}
		return truncateRunes(strings.Trim(oneLine(got), " .:;,-"), 60)
	}
	return spec.Sections[len(spec.Sections)-1].ID
}

// matchesLanguage reports whether the written statements are in lang. Text
// too short or too mixed to tell is taken as matching: the check never
// fails what it cannot read.
func matchesLanguage(ws []Written, lang string) bool {
	var b strings.Builder
	for _, w := range ws {
		b.WriteString(w.Text)
		b.WriteString("\n")
	}
	got := doclang.Detect(b.String())
	return !got.Known() || got.Code == lang
}

// lead writes the lead of a brief from the statements the groups wrote.
func (w *writer) lead(ctx context.Context, written []Written) ([]Written, bool) {
	return w.derive(ctx, written, sectionLead, 2, "")
}

// maxDiffers bounds the aspects of a comparison a "what differs" sentence
// is written for.
const maxDiffers = 4

// differs writes what differs between the subjects of a comparison, one
// call per aspect that has statements about several things: a small model
// that is given the whole comparison restates it, one that is given an
// aspect says how its statements differ.
func (w *writer) differs(ctx context.Context, written []Written) ([]Written, bool) {
	var order []string
	byAspect := map[string][]Written{}
	for _, wr := range written {
		if wr.Section == sectionDiffers || wr.Section == "" {
			continue
		}
		if _, ok := byAspect[wr.Section]; !ok {
			order = append(order, wr.Section)
		}
		byAspect[wr.Section] = append(byAspect[wr.Section], wr)
	}
	var out []Written
	asked := 0
	for _, aspect := range order {
		if asked >= maxDiffers || len(byAspect[aspect]) < 2 {
			continue
		}
		asked++
		got, ok := w.derive(ctx, byAspect[aspect], sectionDiffers, 1, aspect)
		if ok {
			out = append(out, got...)
		}
	}
	return out, len(out) > 0
}

// derive writes the sections named by id from the statements already
// written: each of its statements cites written ones, and takes their
// sources.
func (w *writer) derive(ctx context.Context, written []Written, id string, most int, focus string) ([]Written, bool) {
	if !w.budget.take() {
		return nil, false
	}
	items := make([]item, 0, len(written))
	idsOf := map[int][]string{}
	for i, wr := range written {
		if i >= w.lim.FlatMax {
			break
		}
		n := i + 1
		items = append(items, item{n: n, stmt: consolidate.Statement{Text: wr.Text, ID: fmt.Sprintf("w%d", n)}})
		idsOf[n] = wr.IDs
	}
	var sec []SectionSpec
	for _, s := range w.spec.Sections {
		if s.ID == id {
			sec = append(sec, s)
		}
	}
	pi := w.promptFor(sec, items, most, focus, id == sectionLead)
	// A lead or a difference restates what is written: it opens with no
	// marker of its own.
	pi.Disagree, pi.Updated = "", ""
	pi.Derived = id == sectionDiffers
	got, _, err := w.once(ctx, pi, items)
	if err != nil {
		return nil, false
	}
	out := make([]Written, 0, len(got))
	for _, g := range got {
		var ids []string
		seen := map[string]bool{}
		for _, wid := range g.IDs {
			var n int
			if _, err := fmt.Sscanf(wid, "w%d", &n); err != nil {
				continue
			}
			for _, id := range idsOf[n] {
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
		if len(ids) == 0 {
			continue
		}
		out = append(out, Written{Section: id, Text: g.Text, IDs: ids})
	}
	return out, len(out) > 0
}
