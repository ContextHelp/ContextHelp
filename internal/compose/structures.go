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

// The seven structures.
const (
	Answer     = "answer"
	Brief      = "brief"
	Timeline   = "timeline"
	Comparison = "comparison"
	FAQ        = "faq"
	Decisions  = "decisions"
	Conflicts  = "conflicts"
)

// Structures lists the structures in the order the docs name them.
var Structures = []string{Answer, Brief, Timeline, Comparison, FAQ, Decisions, Conflicts}

// IsStructure reports whether name is one of Structures.
func IsStructure(name string) bool { return slices.Contains(Structures, name) }

// headingConflicts is the heading key of the conflicts block.
const headingConflicts = "Conflicts"

// Order keys of a section's statements.
const (
	// OrderRelevance keeps the writer's order, which follows the set's
	// ranking.
	OrderRelevance = "relevance"
	// OrderDate sorts by the date of the cited statements, undated last.
	OrderDate = "date"
)

// Grouping keys of a section's statements.
const (
	GroupNone = ""
	// GroupEntity puts a statement under the entity of its first source.
	GroupEntity = "entity"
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
	// Group is GroupNone or GroupEntity.
	Group string
}

// Spec is a structure as data: its sections, its order, what it must show.
// The writer's prompt and the renderer both read it; nothing about a
// structure is prose in code.
type Spec struct {
	Name string
	// Intent is the question the structure answers, for the writer and
	// the docs.
	Intent string
	// Sections are the model-written sections in print order. FreeForm
	// structures let the writer name the sections (a comparison's aspects,
	// a FAQ's questions); Sections then holds the one the others fall
	// back to.
	Sections []SectionSpec
	FreeForm bool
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
	// More is how many passages of the statements the writer was given and
	// did not write are printed as they are, after the sections: the quote
	// and its credit, no model words. A writer drops facts; the passages
	// are what a reader would otherwise have to look for.
	More int
	// ThreadBlock is true when contradictions and updates print in their
	// own block after the sections (every structure but conflicts, whose
	// body they are).
	ThreadBlock bool
}

var specs = map[string]Spec{
	Answer: {
		Name: Answer, Intent: "a fact lookup: one to three sentences, then sources",
		Sections: []SectionSpec{{ID: "answer", Heading: "Answer", Purpose: "two or three complete sentences of 15 to 30 words that answer the question, naming the subject and giving the figures; when sources disagree, state both values", Max: 3, Order: OrderRelevance}},
		Feed:     40, More: 6, ThreadBlock: true,
	},
	Brief: {
		Name: Brief, Intent: "an overview of a topic: a lead, key facts by entity, conflicts, sources",
		Sections: []SectionSpec{
			{ID: "lead", Heading: "Overview", Purpose: "one or two sentences that say what the topic is and what matters most", Max: 2, Order: OrderRelevance},
			{ID: "facts", Heading: "KeyFacts", Purpose: "the key facts, one statement each, each about one entity", Order: OrderRelevance, Group: GroupEntity},
		},
		Feed: 45, Fat: true, More: 80, ThreadBlock: true,
	},
	Timeline: {
		Name: Timeline, Intent: "how the topic evolved or what changed: dated entries from oldest to newest, the current state and what it replaced",
		Sections: []SectionSpec{{ID: "entries", Heading: "Timeline", Purpose: "one dated entry per event or change, with its date or year in the statement", Order: OrderDate}},
		Feed:     45, Fat: true, More: 80, ThreadBlock: true,
	},
	Comparison: {
		Name: Comparison, Intent: "two or more subjects side by side, by aspect",
		Sections: []SectionSpec{{ID: "other", Heading: "Comparison", Purpose: "a statement about one subject on this aspect", Order: OrderRelevance}},
		FreeForm: true, Feed: 45, Fat: true, More: 80, ThreadBlock: true,
	},
	FAQ: {
		Name: FAQ, Intent: "the recurring questions and their answers",
		Sections: []SectionSpec{{ID: "other", Heading: "FAQ", Purpose: "the answer to this question", Order: OrderRelevance}},
		FreeForm: true, Feed: 45, Fat: true, More: 80, ThreadBlock: true,
	},
	Decisions: {
		Name: Decisions, Intent: "what was decided and why: decisions by date with their rationale",
		Sections: []SectionSpec{{ID: "decisions", Heading: "Decisions", Purpose: "one statement per decision, with its rationale when a source gives one", Order: OrderDate}},
		Prefer:   []string{"decision"}, Feed: 45, Fat: true, More: 80, ThreadBlock: true,
	},
	Conflicts: {
		Name: Conflicts, Intent: "open questions and contradictions: every thread of disagreement with both sides, every open question",
		Sections: []SectionSpec{
			{ID: "disagree", Heading: headingConflicts, Purpose: "a place where numbered statements give different values or opposite claims about the same thing: state each value and list the numbers of both sides; never say which one is right", Order: OrderRelevance},
			{ID: "open", Heading: "OpenQuestions", Purpose: "one statement per open question that no source settles", Order: OrderRelevance},
		},
		Prefer: []string{"open_question"}, Feed: 45, Fat: true,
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
