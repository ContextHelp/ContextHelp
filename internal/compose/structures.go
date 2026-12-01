// Package compose writes a consolidated knowledge set for a person
// (ADR-087 section 5): one of seven structures chosen from the intent, the
// statements written by a model in the instance's main language, and every
// quote and credit attached by code from the stored claims. The model
// returns {section, statement, ids}; it never types a quote or a credit,
// so neither can be invented.
package compose

import (
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// The eight structures.
const (
	Answer     = "answer"
	Brief      = "brief"
	Timeline   = "timeline"
	Changes    = "changes"
	Comparison = "comparison"
	FAQ        = "faq"
	Decisions  = "decisions"
	Conflicts  = "conflicts"
)

// Structures lists the structures in the order the docs name them.
var Structures = []string{Answer, Brief, Timeline, Changes, Comparison, FAQ, Decisions, Conflicts}

// IsStructure reports whether name is one of Structures.
func IsStructure(name string) bool { return slices.Contains(Structures, name) }

// The heading keys of the conflicts and updates blocks.
const (
	headingConflicts = "Conflicts"
	headingUpdates   = "Updates"
)

// Order keys of a section's statements.
const (
	// OrderRelevance keeps the writer's order, which follows the set's
	// ranking.
	OrderRelevance = "relevance"
	// OrderDate sorts by the date the sources give the statement, the
	// dated ones oldest first, the others last under their own heading.
	OrderDate = "date"
)

// SectionSpec is one section of a structure.
type SectionSpec struct {
	// ID is what the writer names the section in its JSON.
	ID string
	// Heading names the doclang.FixedStrings heading the section prints
	// under ("" prints none).
	Heading string
	// Purpose tells the writer what belongs in the section.
	Purpose string
	// Max is how many statements the section keeps (0: no bound beyond
	// the writer's).
	Max int
	// Order is OrderRelevance or OrderDate.
	Order string
	// Free is true when the writer names the subsections itself (the
	// aspects of a brief or a comparison, the questions of a FAQ): the
	// section prints one subsection per label, in the order the labels
	// first appear, labels that read alike merged.
	Free bool
	// Labels bounds the subsections of a free section (the labels with the
	// most statements stay), PerLabel the statements of each, Cap the
	// statements of a dated section (the writer's first, the most
	// important). A document is for reading: what a bound leaves out is
	// counted in the result, never silent.
	Labels, PerLabel, Cap int
	// Align is true when each subsection lists the same subjects in the
	// same order, a subject the sources say nothing about on an aspect
	// said so (a comparison).
	Align bool
}

// Spec is a structure as data: its sections, its order, what it must show.
// The writer's prompt and the renderer both read it; nothing about a
// structure is prose in code.
type Spec struct {
	Name string
	// Intent is the question the structure answers, for the writer and
	// the docs.
	Intent string
	// Sections are the model-written sections in print order.
	Sections []SectionSpec
	// Feed is how many statements the structure reads at most when it does
	// not write a fat topic by groups (Fat false): the best ranked.
	Feed int
	// Fat is true when a set too large for one call is written group by
	// group (a brief of a fat topic); false for a structure that reads the
	// best statements only (an answer).
	Fat bool
	// Prefer lists the claim kinds the structure reads first (a decision
	// log reads decisions).
	Prefer []string
	// Fold is how many passages of the statements the writer was given
	// and did not write are placed into the document as they are (the
	// quote and its credit, no model words): in the subsection they
	// belong to, in the chronology at their date, or under "also in the
	// sources". A writer drops facts; the passages are what a reader
	// would otherwise have to look for.
	Fold int
	// Quotes is how many quotes print under one statement.
	Quotes int
	// Write is the most statements one writer call is asked for when the
	// sections do not bound it (0: up to 30, or as many as it is given).
	Write int
	// ThreadBlock is true when contradictions and updates print in their
	// own block after the sections (every structure but conflicts, whose
	// body they are).
	ThreadBlock bool
	// Relations is true when the writer is also asked, in a call of its
	// own, which of the statements it reads disagree or replace one another:
	// the claim links of a small model find few, and a document that says
	// nothing of a disagreement it holds both sides of smooths it into a
	// value. What it finds prints with the stored threads.
	Relations bool
	// OnTopic drops the written statements none of whose sources is about
	// what the question names, when the set holds enough that are: a
	// document about a tower does not carry the Games its city hosted.
	// KeepChanges keeps of a `changes` document the statements that state a
	// change (they cite a member of a thread, or two statements whose
	// figures differ) and drops the facts that did not change.
	OnTopic, KeepChanges bool
	// CitedThreadsOnly limits the thread block to the threads one of
	// whose statements the document states: a short answer carries no
	// conflict about something else.
	CitedThreadsOnly bool
}

// The IDs of the sections of relations the writer finds.
const (
	sectionDisagree = "disagree"
	sectionUpdates  = "updates"
)

// relationSections are the sections of the call that looks for relations:
// they print under the headings of the stored threads.
var relationSections = []SectionSpec{
	{ID: sectionDisagree, Heading: headingConflicts, Purpose: "a place where numbered statements give different values or opposite claims about the same thing: state each value and list the numbers of both sides; never say which one is right", Order: OrderRelevance},
	{ID: sectionUpdates, Heading: headingUpdates, Purpose: "a place where a later numbered statement replaces an earlier value of the same thing: state the earlier value, the new value and when, listing the numbers of both", Order: OrderRelevance},
}

// sections are the sections a document prints: the spec's, then those of
// the relations the writer found.
func (s Spec) sections() []SectionSpec {
	if !s.Relations {
		return s.Sections
	}
	return append(append([]SectionSpec(nil), s.Sections...), relationSections...)
}

// freeSection is the section a spec lets the writer label, if any.
func (s Spec) freeSection() (SectionSpec, bool) {
	for _, sec := range s.Sections {
		if sec.Free {
			return sec, true
		}
	}
	return SectionSpec{}, false
}

var specs = map[string]Spec{
	Answer: {
		Name: Answer, Intent: "a fact lookup: the answer first, then the evidence behind it",
		Sections: []SectionSpec{
			{ID: "answer", Heading: "Answer", Purpose: "one or two complete sentences of 15 to 30 words that answer the question directly, naming the subject and giving the figures; when sources give different values, state both", Max: 2, Order: OrderRelevance},
			{ID: "support", Heading: "Support", Purpose: "up to two more sentences of 15 to 30 words: the facts of the sources that back the answer or qualify it (other values, dates, scope)", Max: 2, Order: OrderRelevance},
		},
		Feed: 60, Fold: 2, Quotes: 3, ThreadBlock: true, CitedThreadsOnly: true, Relations: true, OnTopic: true,
	},
	Brief: {
		Name: Brief, Intent: "an overview of a topic: a lead, then sections by aspect, no fact twice",
		Sections: []SectionSpec{
			{ID: "lead", Heading: "Overview", Purpose: "one or two sentences that say what the topic is and what matters most", Max: 2, Order: OrderRelevance},
			{ID: "facets", Purpose: "the facts of this aspect of the topic, one statement each", Order: OrderRelevance, Free: true, Labels: 10, PerLabel: 6},
		},
		Feed: 45, Fat: true, Fold: 60, Quotes: 3, ThreadBlock: true, Relations: true, OnTopic: true,
	},
	Timeline: {
		Name: Timeline, Intent: "how the topic evolved: dated entries from oldest to newest; where a value changed, what it was and what it became",
		Sections: []SectionSpec{{ID: "entries", Heading: "Timeline", Purpose: "one entry per event or change, with its date in the statement; where a value changed, say what it was and what it became", Order: OrderDate, Cap: 50}},
		Feed:     45, Fat: true, Fold: 50, Quotes: 3, ThreadBlock: true, Relations: true, OnTopic: true,
	},
	Changes: {
		Name: Changes, Intent: "what changed: each changed fact with its earlier value, its new value, and when and from which source the new one comes",
		Sections: []SectionSpec{{ID: "changes", Heading: "Changes", Purpose: "one statement per change: what changed, the earlier value, the new value and when; cite the numbers of the earlier and of the new statement; leave out facts that did not change", Order: OrderDate}},
		Feed:     45, Fat: true, Quotes: 3, ThreadBlock: true, Relations: true, OnTopic: true, KeepChanges: true,
	},
	Comparison: {
		Name: Comparison, Intent: "two or more subjects side by side, aspect by aspect, then what differs",
		Sections: []SectionSpec{
			{ID: "aspects", Heading: "Comparison", Purpose: "a statement about one subject on this aspect", Order: OrderRelevance, Free: true, Align: true, Labels: 6},
			{ID: "differs", Heading: "Differs", Purpose: "one sentence of 20 to 40 words that names each subject with its own value for the aspect and says how they differ, or that they agree; cite the numbers of the statements it compares", Order: OrderRelevance},
		},
		Feed: 45, Fold: 20, Quotes: 3, Write: 24, ThreadBlock: true, Relations: true, OnTopic: true,
	},
	FAQ: {
		Name: FAQ, Intent: "the recurring questions and their answers",
		Sections: []SectionSpec{{ID: "questions", Heading: "FAQ", Purpose: "the answer to this question", Order: OrderRelevance, Free: true}},
		Feed:     45, Fat: true, Fold: 8, Quotes: 2, ThreadBlock: true, Relations: true,
	},
	Decisions: {
		Name: Decisions, Intent: "what was decided and why: decisions by date with their rationale",
		Sections: []SectionSpec{{ID: "decisions", Heading: "Decisions", Purpose: "one statement per decision, with its rationale when a source gives one", Order: OrderDate, Cap: 24}},
		Prefer:   []string{"decision"}, Feed: 45, Fat: true, Fold: 8, Quotes: 2, ThreadBlock: true, Relations: true,
	},
	Conflicts: {
		Name: Conflicts, Intent: "open questions and contradictions: every thread of disagreement with both sides, every open question",
		Sections: []SectionSpec{
			{ID: "disagree", Heading: headingConflicts, Purpose: "a place where numbered statements give different values or opposite claims about the same thing: state each value and list the numbers of both sides; never say which one is right", Order: OrderRelevance},
			{ID: "open", Heading: "OpenQuestions", Purpose: "one statement per open question that no source settles", Order: OrderRelevance, Cap: 10},
		},
		Prefer: []string{"open_question"}, Feed: 45, Fat: true, Quotes: 3,
	},
}

// SpecOf returns the spec of a structure.
func SpecOf(name string) (Spec, bool) {
	s, ok := specs[name]
	return s, ok
}

// heading resolves a spec's heading key to the fixed string of a language.
func heading(fs doclang.FixedStrings, key string) string {
	switch key {
	case "Answer":
		return fs.Answer
	case "Support":
		return fs.Support
	case "Differs":
		return fs.Differs
	case "Changes":
		return fs.Changes
	case headingUpdates:
		return fs.Updates
	case "Overview":
		return fs.Overview
	case "KeyFacts":
		return fs.KeyFacts
	case "Timeline":
		return fs.Timeline
	case "Comparison":
		return fs.Comparison
	case "FAQ":
		return fs.FAQ
	case "Decisions":
		return fs.Decisions
	case "OpenQuestions":
		return fs.OpenQuestions
	case headingConflicts:
		return fs.Conflicts
	}
	return ""
}
