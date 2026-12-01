package compose

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// A comparison lists every subject under every aspect, so each statement
// needs its subject. A small model does not say which it is about, and the
// entities of a statement do not name the subject in another language ("la
// tour Eiffel" and "Eiffel Tower" are two entities), so code reads it: the
// words that name one subject and no other, in what the statement says, in
// the statements it cites, and in the document those come from.

// nameTokens are the distinctive words of a label.
func nameTokens(label string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(entitylabel.Norm(label), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if utf8.RuneCountInString(w) >= 4 && !doclang.IsFunctionWord(w) {
			out[w] = true
		}
	}
	return out
}

// indexSubjects reads the words that name each subject alone, and the
// subject each object of the set is about: the one whose words its
// statements use most.
func (r *renderer) indexSubjects() {
	r.subjectTokens = map[string]map[string]bool{}
	all := map[string]int{}
	for _, subj := range r.subjects {
		toks := nameTokens(r.label(subj))
		r.subjectTokens[subj] = toks
		for t := range toks {
			all[t]++
		}
	}
	for _, toks := range r.subjectTokens {
		for t := range toks {
			if all[t] > 1 {
				delete(toks, t)
			}
		}
	}
	counts := map[string]map[string]int{}
	for _, s := range r.set.Statements {
		for _, e := range s.Evidence {
			if counts[e.ObjectID] == nil {
				counts[e.ObjectID] = map[string]int{}
			}
			for subj, n := range r.tally(s.Text) {
				counts[e.ObjectID][subj] += n
			}
		}
	}
	r.objectSubject = map[string]string{}
	for obj, c := range counts {
		if subj := pick(c); subj != "" {
			r.objectSubject[obj] = subj
		}
	}
}

// tally counts, per subject, the words of its name a text uses.
func (r *renderer) tally(text string) map[string]int {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(entitylabel.Norm(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		words[w] = true
	}
	out := map[string]int{}
	for subj, toks := range r.subjectTokens {
		for t := range toks {
			if words[t] {
				out[subj]++
			}
		}
	}
	return out
}

// pick is the one subject with the most, "" on a tie or nothing.
func pick(c map[string]int) string {
	best, n, tie := "", 0, false
	for subj, v := range c {
		switch {
		case v > n:
			best, n, tie = subj, v, false
		case v == n && v > 0:
			tie = true
		}
	}
	if tie {
		return ""
	}
	return best
}

// resolveSubject is the subject of a comparison a written statement is
// about: what it says, else what its entities name, else what the
// statements it cites say, else what their documents are about.
func (r *renderer) resolveSubject(w Written) string {
	if s := pick(r.tally(w.Text)); s != "" {
		return s
	}
	for _, subj := range r.subjects {
		for _, id := range w.IDs {
			for _, e := range r.byID[id].Entities {
				if e == subj {
					return subj
				}
			}
		}
	}
	cited := map[string]int{}
	for _, id := range w.IDs {
		for subj, n := range r.tally(r.byID[id].Text) {
			cited[subj] += n
		}
	}
	if s := pick(cited); s != "" {
		return s
	}
	objs := map[string]int{}
	for _, id := range w.IDs {
		for _, e := range r.byID[id].Evidence {
			if s := r.objectSubject[e.ObjectID]; s != "" {
				objs[s]++
			}
		}
	}
	return pick(objs)
}

// topicTokens are the distinctive words of the entities the question names:
// the labels they print under, and their slugs, which carry the name the
// other language gives them ("la-tour-eiffel").
func (r *renderer) indexTopic() {
	r.topic = map[string]bool{}
	for _, e := range r.set.Entities {
		if !e.Linked {
			continue
		}
		for t := range nameTokens(e.Label) {
			r.topic[t] = true
		}
		for t := range slugTokens(e.Slug) {
			r.topic[t] = true
		}
	}
}

// slugTokens are the distinctive words of an entity slug, its namespace
// left out.
func slugTokens(slug string) map[string]bool {
	if _, name, ok := strings.Cut(slug, "/"); ok {
		slug = name
	}
	return nameTokens(strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(slug))
}

// about reports whether a statement is about the question: its source
// mentions an entity the question names and, when it says what it is about,
// one of its entities is one the question names, in either language. A
// statement of a document on the Games that mentions the tower is about the
// Games.
func (r *renderer) about(s consolidate.Statement) bool {
	if !s.OnTopic {
		return false
	}
	if len(s.Entities) == 0 || len(r.topic) == 0 {
		return true
	}
	for _, e := range s.Entities {
		for t := range slugTokens(e) {
			if r.topic[t] {
				return true
			}
		}
	}
	return false
}
