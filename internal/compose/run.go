package compose

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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

// sectionLead is the ID of the lead section of a brief.
const sectionLead = "lead"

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
	// The document shows the threads of what the writer was given, whole.
	set := withFedThreads(in.Set, groups)
	res.Threads = set.Threads
	rd := newRenderer(spec, fs, in.Language, set, lim.QuoteRunes)
	budget := &callBudget{max: lim.MaxCalls}
	w := &writer{gen: gen, lim: lim, lang: in.Language, query: in.Query, spec: spec, glossary: glossary, budget: budget}

	var written []Written
	var err error
	if hier {
		written, err = w.writeGroups(ctx, groups, res)
	} else {
		written, err = w.writeFlat(ctx, groups[0], set, fs, res)
	}
	if err != nil {
		return nil, err
	}
	if int(budget.n.Load()) >= lim.MaxCalls {
		res.Warnings = append(res.Warnings, WarnCallCap)
	}
	statements := make([]Statement, 0, len(written))
	for _, wr := range written {
		statements = append(statements, rd.attach(wr))
	}
	res.Statements = statements
	res.Further = rd.further(pickPool(spec, in.Set), statements, spec.More)
	res.Calls = int(budget.n.Load())
	if res.Dropped > 0 {
		res.Warnings = append(res.Warnings, WarnDropped)
	}
	if res.NotWritten > 0 {
		res.Warnings = append(res.Warnings, WarnNotWritten)
	}
	res.Text = rd.render(statements, res.Further, res.Unavailable, in.Selection, in.Query)
	if errs := citation.ValidateCitations(citation.ParseCitations(res.Text), objectMap(in.Set)); len(errs) > 0 {
		return nil, fmt.Errorf("compose: a credit names an object outside the set: %w", errs[0])
	}
	return res, nil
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
		label := heading(fs, w.spec.Sections[len(w.spec.Sections)-1].Heading)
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
	pi := promptInput{Query: w.query, Language: w.lang, Spec: w.spec, Sections: sections, Items: g.items, Glossary: w.glossary, Max: max, Focus: focus, Lead: lead}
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
	return max(min(items, 30), 3)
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
			if seen[id] || !idAgrees(cleanStatement(r.Text), items[n-1].stmt, w.lang) {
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
	if len(out) == 0 {
		return nil, dropped, errors.New("the reply holds no statement with a valid id")
	}
	return out, dropped, nil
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
// in any case, the last section otherwise; a free-form structure keeps the
// label the writer gave.
func normalizeSection(spec Spec, got string) string {
	low := strings.ToLower(strings.TrimSpace(got))
	for _, s := range spec.Sections {
		if strings.ToLower(s.ID) == low {
			return s.ID
		}
	}
	if spec.FreeForm && strings.TrimSpace(got) != "" {
		return truncateRunes(oneLine(got), 100)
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

// lead writes the lead of a hierarchical document from the statements the
// groups wrote.
func (w *writer) lead(ctx context.Context, written []Written) ([]Written, bool) {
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
		if s.ID == sectionLead {
			sec = append(sec, s)
		}
	}
	pi := promptInput{Query: w.query, Language: w.lang, Spec: w.spec, Sections: sec, Items: items, Glossary: w.glossary, Max: 2, Lead: true}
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
		out = append(out, Written{Section: sectionLead, Text: g.Text, IDs: ids})
	}
	return out, len(out) > 0
}
