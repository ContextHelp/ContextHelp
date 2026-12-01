// Package consolidation measures whether the answer surfaces return the
// consolidated knowledge on a topic when that knowledge is split across
// languages: every related item in both languages, contradictions and
// updates surfaced, written in the instance language, each statement
// credited to its original passage, structured for the intent.
//
// The package holds the fixture types, the deterministic scorers, the pass
// bar and the judge client. The runner lives in cmd/consolidation-eval.
// Corpus text is fetched, never committed: fixtures hold titles, URLs and
// ground-truth anchors; only short handwritten notes carry their own text.
package consolidation

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Languages the corpus and the requests use.
const (
	LangEN = "en"
	LangFR = "fr"
)

// Document sources.
const (
	SourceWikipedia   = "wikipedia"
	SourceHandwritten = "handwritten"
)

// Request intents.
const (
	IntentFact       = "fact"       // one fact lookup
	IntentOverview   = "overview"   // brief on the topic
	IntentTimeline   = "timeline"   // ordered by date
	IntentComparison = "comparison" // two subjects side by side
	IntentChanged    = "changed"    // what changed / newer values
	IntentOpen       = "open"       // open questions and contradictions
)

// Intents lists every intent in report order.
var Intents = []string{IntentFact, IntentOverview, IntentTimeline, IntentComparison, IntentChanged, IntentOpen}

// Relation types between two items.
const (
	RelComplements = "complements" // A and B add to each other
	RelUpdates     = "updates"     // B is newer than A and replaces its value
	RelContradicts = "contradicts" // A and B disagree
)

// Doc is one corpus document. Wikipedia documents are fetched; handwritten
// documents carry their text inline and are marked as such.
type Doc struct {
	ID       string `json:"id"`
	Lang     string `json:"lang"`
	Title    string `json:"title"`
	Source   string `json:"source"`
	Topic    string `json:"topic"`
	Date     string `json:"date,omitempty"`      // document date (handwritten notes)
	MaxChars int    `json:"max_chars,omitempty"` // excerpt cap, wikipedia only
	Text     string `json:"text,omitempty"`      // handwritten only
}

// Item is one ground-truth knowledge item: a claim a document makes. The
// anchors are language-neutral literals (numbers, names) that all occur in
// one sentence of the document; that sentence is the item's original
// passage. The claim is a neutral paraphrase for the judge and the report.
type Item struct {
	ID      string   `json:"id"`
	Doc     string   `json:"doc"`
	Claim   string   `json:"claim"`
	Anchors []string `json:"anchors"`
	Date    string   `json:"date,omitempty"` // when the claim holds, for timelines
}

// Relation links two items of a topic. For updates, B is the newer value
// that replaces A's. Contradicts is symmetric.
type Relation struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	A    string `json:"a"`
	B    string `json:"b"`
	Note string `json:"note,omitempty"`
}

// Topic groups the documents, items and relations on one subject.
type Topic struct {
	ID        string              `json:"id"`
	Fat       bool                `json:"fat,omitempty"`
	Labels    map[string]string   `json:"labels"`
	ScopeTags map[string][]string `json:"scope_tags"` // tags a user scopes compose by, per language
	Docs      []string            `json:"docs"`
	Items     []Item              `json:"items"`
	Relations []Relation          `json:"relations,omitempty"`
}

// Request is one question or brief request with its expected knowledge.
type Request struct {
	ID        string   `json:"id"`
	Topics    []string `json:"topics"`
	Intent    string   `json:"intent"`
	Lang      string   `json:"lang"` // language the request is written in
	Text      string   `json:"text"`
	Items     []string `json:"items"`               // item ids the response should carry
	Relations []string `json:"relations,omitempty"` // relation ids the response should surface
	MinDocs   int      `json:"min_docs,omitempty"`  // distinct documents a fat topic response should draw on
}

// Fixtures is the loaded and indexed fixture set.
type Fixtures struct {
	Docs     []Doc
	Topics   []Topic
	Requests []Request

	DocByID   map[string]Doc
	TopicByID map[string]Topic
	ItemByID  map[string]Item
	RelByID   map[string]Relation
	ItemTopic map[string]string // item id -> topic id
	RelTopic  map[string]string
}

// FixturesDir is the directory holding the fixture files.
func FixturesDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "fixtures"
	}
	return filepath.Join(filepath.Dir(file), "fixtures")
}

// Load reads and indexes the fixture set from dir.
func Load(dir string) (*Fixtures, error) {
	f := &Fixtures{}
	if err := readJSON(filepath.Join(dir, "corpus.json"), &f.Docs); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "topics.json"), &f.Topics); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "requests.json"), &f.Requests); err != nil {
		return nil, err
	}
	f.index()
	return f, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path) // #nosec G304 -- fixture path
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

func (f *Fixtures) index() {
	f.DocByID = map[string]Doc{}
	f.TopicByID = map[string]Topic{}
	f.ItemByID = map[string]Item{}
	f.RelByID = map[string]Relation{}
	f.ItemTopic = map[string]string{}
	f.RelTopic = map[string]string{}
	for _, d := range f.Docs {
		f.DocByID[d.ID] = d
	}
	for _, t := range f.Topics {
		f.TopicByID[t.ID] = t
		for _, it := range t.Items {
			f.ItemByID[it.ID] = it
			f.ItemTopic[it.ID] = t.ID
		}
		for _, r := range t.Relations {
			f.RelByID[r.ID] = r
			f.RelTopic[r.ID] = t.ID
		}
	}
}

// TopicDocs is the set of document ids the request's topics cover.
func (f *Fixtures) TopicDocs(r Request) map[string]bool {
	out := map[string]bool{}
	for _, tid := range r.Topics {
		for _, d := range f.TopicByID[tid].Docs {
			out[d] = true
		}
	}
	return out
}

// ItemLang is the language of the document an item comes from.
func (f *Fixtures) ItemLang(itemID string) string {
	return f.DocByID[f.ItemByID[itemID].Doc].Lang
}

// checker collects fixture errors.
type checker struct{ errs []error }

func (c *checker) add(format string, a ...any) { c.errs = append(c.errs, fmt.Errorf(format, a...)) }

// Validate checks the fixture set against the fetched document text. text
// maps doc id to its excerpt; a nil map skips the checks that need it.
func (f *Fixtures) Validate(text map[string]string) []error {
	var c checker
	f.checkDocs(&c)
	f.checkTopics(&c, text)
	f.checkRequests(&c)
	return c.errs
}

func (f *Fixtures) checkDocs(c *checker) {
	seen := map[string]bool{}
	for _, d := range f.Docs {
		if seen[d.ID] {
			c.add("doc %s: duplicate id", d.ID)
		}
		seen[d.ID] = true
		if d.Lang != LangEN && d.Lang != LangFR {
			c.add("doc %s: lang %q", d.ID, d.Lang)
		}
		switch d.Source {
		case SourceWikipedia:
			if d.Text != "" {
				c.add("doc %s: wikipedia doc must not carry text", d.ID)
			}
			if d.MaxChars <= 0 {
				c.add("doc %s: max_chars required", d.ID)
			}
		case SourceHandwritten:
			if strings.TrimSpace(d.Text) == "" {
				c.add("doc %s: handwritten doc without text", d.ID)
			}
		default:
			c.add("doc %s: source %q", d.ID, d.Source)
		}
	}
}

func (f *Fixtures) checkTopics(c *checker, text map[string]string) {
	docTopic := map[string]string{}
	seenItem := map[string]bool{}
	seenRel := map[string]bool{}
	for _, t := range f.Topics {
		for _, id := range t.Docs {
			d, ok := f.DocByID[id]
			if !ok {
				c.add("topic %s: unknown doc %s", t.ID, id)
				continue
			}
			if d.Topic != t.ID {
				c.add("topic %s: doc %s declares topic %s", t.ID, id, d.Topic)
			}
			docTopic[id] = t.ID
		}
		if t.Fat && len(t.Docs) < 6 {
			c.add("topic %s: fat topic needs at least 6 docs, has %d", t.ID, len(t.Docs))
		}
		for _, l := range []string{LangEN, LangFR} {
			if t.Labels[l] == "" {
				c.add("topic %s: no %s label", t.ID, l)
			}
			if len(t.ScopeTags[l]) == 0 {
				c.add("topic %s: no %s scope tags", t.ID, l)
			}
		}
		for _, it := range t.Items {
			if seenItem[it.ID] {
				c.add("item %s: duplicate id", it.ID)
			}
			seenItem[it.ID] = true
			f.checkItem(c, t, it, docTopic, text)
		}
		for _, r := range t.Relations {
			if seenRel[r.ID] {
				c.add("relation %s: duplicate id", r.ID)
			}
			seenRel[r.ID] = true
			switch r.Type {
			case RelComplements, RelUpdates, RelContradicts:
			default:
				c.add("relation %s: type %q", r.ID, r.Type)
			}
			for _, id := range []string{r.A, r.B} {
				if f.ItemTopic[id] != t.ID {
					c.add("relation %s: item %s not in topic %s", r.ID, id, t.ID)
				}
			}
		}
	}
}

func (f *Fixtures) checkItem(c *checker, t Topic, it Item, docTopic map[string]string, text map[string]string) {
	if docTopic[it.Doc] != t.ID {
		c.add("item %s: doc %s not in topic %s", it.ID, it.Doc, t.ID)
	}
	if len(it.Anchors) == 0 {
		c.add("item %s: no anchors", it.ID)
	}
	if text == nil {
		return
	}
	body, ok := text[it.Doc]
	if !ok {
		c.add("item %s: no text for doc %s", it.ID, it.Doc)
		return
	}
	if Sentence(body, it.Anchors) == "" {
		c.add("item %s: anchors %v not in one sentence of %s", it.ID, it.Anchors, it.Doc)
	}
	for _, d := range f.Docs {
		if d.Topic == t.ID {
			continue
		}
		if s := Sentence(text[d.ID], it.Anchors); s != "" {
			c.add("item %s: anchors %v also meet in a sentence of %s (another topic): choose anchors that only this fact has", it.ID, it.Anchors, d.ID)
		}
	}
}

func (f *Fixtures) checkRequests(c *checker) {
	seen := map[string]bool{}
	for _, r := range f.Requests {
		if seen[r.ID] {
			c.add("request %s: duplicate id", r.ID)
		}
		seen[r.ID] = true
		f.checkRequest(c, r)
	}
}

func (f *Fixtures) checkRequest(c *checker, r Request) {
	if r.Lang != LangEN && r.Lang != LangFR {
		c.add("request %s: lang %q", r.ID, r.Lang)
	}
	if !contains(Intents, r.Intent) {
		c.add("request %s: intent %q", r.ID, r.Intent)
	}
	if len(r.Topics) == 0 || len(r.Items) == 0 {
		c.add("request %s: needs topics and items", r.ID)
	}
	if r.Intent == IntentComparison && len(r.Items) < 2 {
		c.add("request %s: comparison needs at least two items", r.ID)
	}
	if r.Intent == IntentOpen && len(r.Relations) == 0 {
		c.add("request %s: open-questions intent needs a relation", r.ID)
	}
	for _, tid := range r.Topics {
		if _, ok := f.TopicByID[tid]; !ok {
			c.add("request %s: unknown topic %s", r.ID, tid)
		}
	}
	for _, id := range r.Items {
		tid, ok := f.ItemTopic[id]
		if !ok || !contains(r.Topics, tid) {
			c.add("request %s: item %s not in its topics", r.ID, id)
		}
	}
	for _, id := range r.Relations {
		rel, ok := f.RelByID[id]
		if !ok || !contains(r.Topics, f.RelTopic[id]) {
			c.add("request %s: relation %s not in its topics", r.ID, id)
			continue
		}
		if !contains(r.Items, rel.A) || !contains(r.Items, rel.B) {
			c.add("request %s: relation %s items not both expected", r.ID, id)
		}
	}
}

// Stats counts what the fixtures cover, for the report and the self-check.
type Stats struct {
	Docs, Wikipedia, Handwritten, Topics, Fat, Items, Requests int
	DocsByLang                                                 map[string]int
	RelByType                                                  map[string]int
	CrossLangRel                                               map[string]int // relations whose items sit in different languages
	ByIntent                                                   map[string]int
	ByLang                                                     map[string]int
}

// Stats summarises the fixture set.
func (f *Fixtures) Stats() Stats {
	s := Stats{Docs: len(f.Docs), Topics: len(f.Topics), Requests: len(f.Requests),
		DocsByLang: map[string]int{}, RelByType: map[string]int{}, CrossLangRel: map[string]int{},
		ByIntent: map[string]int{}, ByLang: map[string]int{}}
	for _, d := range f.Docs {
		s.DocsByLang[d.Lang]++
		if d.Source == SourceWikipedia {
			s.Wikipedia++
		} else {
			s.Handwritten++
		}
	}
	for _, t := range f.Topics {
		if t.Fat {
			s.Fat++
		}
		s.Items += len(t.Items)
		for _, r := range t.Relations {
			s.RelByType[r.Type]++
			if f.ItemLang(r.A) != f.ItemLang(r.B) {
				s.CrossLangRel[r.Type]++
			}
		}
	}
	for _, r := range f.Requests {
		s.ByIntent[r.Intent]++
		s.ByLang[r.Lang]++
	}
	return s
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
