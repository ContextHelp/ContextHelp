// Package classes scores retrieval per failure class: paraphrase, exact
// identifier, table cell, multi-section and long document. It holds the
// synthetic corpus, the queries with their expected object ids, the
// metrics and the scorecard; the tests drive the real retriever.
package classes

import (
	"embed"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed fixtures/corpus.yaml fixtures/queries.yaml
var fixtures embed.FS

// Class names one retrieval failure class.
type Class string

// The failure classes, in report order. Control is not a failure class:
// it holds verbatim-sentence queries every leg must answer, so a stand-in
// that returns nothing cannot pass.
const (
	Paraphrase   Class = "paraphrase"
	Identifier   Class = "identifier"
	TableCell    Class = "table_cell"
	MultiSection Class = "multi_section"
	LongDocument Class = "long_document"
	Control      Class = "control"
)

// Classes lists the failure classes in report order, controls last.
var Classes = []Class{Paraphrase, Identifier, TableCell, MultiSection, LongDocument, Control}

// Doc is one corpus object.
type Doc struct {
	ID   string `yaml:"id"`
	Text string `yaml:"text"`
}

// Query is one retrieval case.
type Query struct {
	ID    string `yaml:"id"`
	Class Class  `yaml:"class"`
	Text  string `yaml:"text"`
	// Expected are the object ids a correct answer needs.
	Expected []string `yaml:"expected"`
	// MustNotOutrank are objects that match the query's tokens but not
	// the thing asked for; none may rank above the right object.
	MustNotOutrank []string `yaml:"must_not_outrank"`
	// Facts are literal strings: each occurs in some expected object, and
	// none occurs in a must-not-outrank object.
	Facts []string `yaml:"facts"`
}

// Load reads the embedded corpus (markers expanded) and queries.
func Load() ([]Doc, []Query, error) {
	var cf struct {
		Docs []Doc `yaml:"docs"`
	}
	if err := readYAML("fixtures/corpus.yaml", &cf); err != nil {
		return nil, nil, err
	}
	for i := range cf.Docs {
		cf.Docs[i].Text = expand(cf.Docs[i].Text)
	}
	var qf struct {
		Queries []Query `yaml:"queries"`
	}
	if err := readYAML("fixtures/queries.yaml", &qf); err != nil {
		return nil, nil, err
	}
	return cf.Docs, qf.Queries, nil
}

func readYAML(name string, v any) error {
	b, err := fixtures.ReadFile(name)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Validate checks the fixtures: unique ids, known objects, and every fact
// present where the query says it is.
func Validate(docs []Doc, qs []Query) []error {
	text := map[string]string{}
	var errs []error
	for _, d := range docs {
		if _, dup := text[d.ID]; dup {
			errs = append(errs, fmt.Errorf("doc %s: duplicate id", d.ID))
		}
		text[d.ID] = d.Text
	}
	known := map[Class]bool{}
	for _, c := range Classes {
		known[c] = true
	}
	seen := map[string]bool{}
	for _, q := range qs {
		if seen[q.ID] {
			errs = append(errs, fmt.Errorf("query %s: duplicate id", q.ID))
		}
		seen[q.ID] = true
		if !known[q.Class] {
			errs = append(errs, fmt.Errorf("query %s: unknown class %q", q.ID, q.Class))
		}
		if len(q.Expected) == 0 {
			errs = append(errs, fmt.Errorf("query %s: no expected objects", q.ID))
		}
		for _, id := range append(append([]string(nil), q.Expected...), q.MustNotOutrank...) {
			if _, ok := text[id]; !ok {
				errs = append(errs, fmt.Errorf("query %s: unknown object %s", q.ID, id))
			}
		}
		for _, f := range q.Facts {
			found := false
			for _, id := range q.Expected {
				if strings.Contains(text[id], f) {
					found = true
				}
			}
			if !found {
				errs = append(errs, fmt.Errorf("query %s: fact %q in no expected object", q.ID, f))
			}
			for _, id := range q.MustNotOutrank {
				if strings.Contains(text[id], f) {
					errs = append(errs, fmt.Errorf("query %s: fact %q also in must-not-outrank %s", q.ID, f, id))
				}
			}
		}
	}
	return errs
}

var markerRE = regexp.MustCompile(`\{\{(pad|table):([^}]*)\}\}`)

// expand replaces the {{pad:N}} and {{table:SEED:N}} markers.
func expand(s string) string {
	return markerRE.ReplaceAllStringFunc(s, func(m string) string {
		sub := markerRE.FindStringSubmatch(m)
		args := strings.Split(sub[2], ":")
		switch sub[1] {
		case "pad":
			n, _ := strconv.Atoi(args[0])
			return pad(n)
		default:
			n, _ := strconv.Atoi(args[1])
			return table(args[0], n)
		}
	})
}

// fillerSentences carry no token any query asks for.
var fillerSentences = []string{
	"Staff sign in at the gate office before entering the working area.",
	"Floor markings show the walkways, and walkways stay clear at all times.",
	"Each shift lead keeps a written log of the equipment used during the shift.",
	"Cleaning supplies are stored in the cupboard beside the main office.",
	"Visitors wear a high-visibility vest and are accompanied by a member of staff.",
	"Lighting faults are reported to the facilities desk on the same day.",
	"Break times are staggered so that the picking aisles are never left unattended.",
	"New starters complete the induction checklist during their first week.",
	"Waste cardboard is flattened and placed in the baler near the east door.",
	"Fire exits are checked at the start of every shift and kept unobstructed.",
	"Hand scanners are charged overnight and returned to the docking rack.",
	"Notice boards in the canteen list the rota for the following fortnight.",
}

// pad returns paragraphs of neutral filler of at least n characters.
func pad(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		fmt.Fprintf(&b, "%s %s\n\n", fillerSentences[i%len(fillerSentences)], fillerSentences[(i*5+3)%len(fillerSentences)])
	}
	return strings.TrimRight(b.String(), "\n")
}

// table returns a pipe table of rows zones with light, standard and heavy
// rates. The seed shifts every rate, so two tables share a shape and zone
// numbers but not a value.
func table(seed string, rows int) string {
	shift := 0.0
	for _, r := range seed {
		shift += float64(r%7) / 10
	}
	var b strings.Builder
	b.WriteString("| Zone | Light | Standard | Heavy |\n|---|---|---|---|\n")
	for z := 1; z <= rows; z++ {
		f := float64(z)
		fmt.Fprintf(&b, "| %d | %.2f | %.2f | %.2f |\n", z, 8+shift+0.55*f, 11+shift+0.7*f, 14+shift+0.9*f)
	}
	return strings.TrimRight(b.String(), "\n")
}
