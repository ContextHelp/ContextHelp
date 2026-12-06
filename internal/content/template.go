package content

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Template limits.
const (
	maxTemplateBytes = 64 << 10
	maxTemplateSlots = 100
	// minQuoteRunes is the shortest quote that can support a value: below it
	// a span matches nearly any text.
	minQuoteRunes = 3
)

// UnfilledMarker is what an unfilled slot leaves in the output: visible,
// greppable, never a plausible guess.
func UnfilledMarker(name string) string { return "[[UNFILLED: " + name + "]]" }

// Slot is one distinct slot of a template.
type Slot struct {
	Name string `json:"name"`
	// Required slots fail --strict when unfilled; {{name?}} and {{?name}}
	// are optional.
	Required bool `json:"required"`
	// Hint is the instruction of {{name: hint}}.
	Hint string `json:"hint,omitempty"`
}

// occurrence is one slot token in the template text.
type occurrence struct {
	name string
	// dropLine removes the whole line when the slot is unfilled: {{?name}}.
	dropLine bool
}

// piece is a literal run or a slot occurrence.
type piece struct {
	text string
	slot *occurrence
}

// Template is a parsed template: front matter, the body as lines of
// literal text and slots, and the distinct slots in first-use order.
type Template struct {
	// Format and Description come from the optional front matter.
	Format      string
	Description string
	Slots       []Slot
	lines       [][]piece
}

var (
	slotNameRe = regexp.MustCompile(`^[a-z][a-z0-9_.]*$`)
	// frontKeyRe is one front matter line.
	frontKeyRe = regexp.MustCompile(`^([a-z_]+):\s*(.*)$`)
)

// ParseTemplate reads a template: text with {{name}} slots (required),
// {{name?}} (optional), {{name: hint}} (with a hint to the generator) and
// {{?name}} (optional, its line removed when unfilled). \{{ is a literal
// {{. Everything outside the braces is copied verbatim. The first lines
// may be front matter between --- lines holding format: and
// description:. There is no logic: no conditionals, loops or calls.
func ParseTemplate(text string) (*Template, error) {
	if len(text) > maxTemplateBytes {
		return nil, invalidf("template is %d bytes; the limit is %d", len(text), maxTemplateBytes)
	}
	if strings.TrimSpace(text) == "" {
		return nil, invalidf("template is empty")
	}
	t := &Template{}
	body, err := t.frontMatter(text)
	if err != nil {
		return nil, err
	}
	index := map[string]int{}
	for n, line := range strings.SplitAfter(body, "\n") {
		if line == "" {
			continue
		}
		pieces, err := t.parseLine(line, n+1, index)
		if err != nil {
			return nil, err
		}
		t.lines = append(t.lines, pieces)
	}
	if len(t.Slots) == 0 {
		return nil, invalidf("template has no slots: write {{name}} where a value goes")
	}
	if len(t.Slots) > maxTemplateSlots {
		return nil, invalidf("template has %d slots; the limit is %d", len(t.Slots), maxTemplateSlots)
	}
	return t, nil
}

// frontMatter splits optional front matter off text and sets Format and
// Description. A leading --- that is not followed by key: lines and a
// closing --- is body (a slide deck's separator).
func (t *Template) frontMatter(text string) (string, error) {
	lines := strings.SplitAfter(text, "\n")
	if strings.TrimRight(lines[0], "\r\n") != "---" {
		return text, nil
	}
	kv := map[string]string{}
	for i := 1; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], "\r\n")
		if l == "---" {
			for k, v := range kv {
				switch k {
				case "format":
					if !slices.Contains(Formats, v) || v == FormatJSON {
						return "", invalidf("template front matter: format %q is not markdown, slides or email", v)
					}
					t.Format = v
				case "description":
					t.Description = v
				default:
					return "", invalidf("template front matter: unknown key %q (known: format, description)", k)
				}
			}
			return strings.Join(lines[i+1:], ""), nil
		}
		m := frontKeyRe.FindStringSubmatch(l)
		if m == nil {
			return text, nil // not front matter
		}
		kv[m[1]] = strings.TrimSpace(m[2])
	}
	return text, nil
}

// parseLine splits one line into literals and slot occurrences, and
// records each new slot in t.Slots.
func (t *Template) parseLine(line string, n int, index map[string]int) ([]piece, error) {
	var pieces []piece
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			pieces = append(pieces, piece{text: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(line); {
		switch {
		case strings.HasPrefix(line[i:], `\{{`):
			lit.WriteString("{{")
			i += 3
		case strings.HasPrefix(line[i:], "{{"):
			end := strings.Index(line[i+2:], "}}")
			if end < 0 {
				return nil, invalidf("template line %d: {{ without a closing }}", n)
			}
			occ, slot, err := parseSlot(line[i+2 : i+2+end])
			if err != nil {
				return nil, invalidf("template line %d: %v", n, err)
			}
			flush()
			pieces = append(pieces, piece{slot: &occ})
			if at, seen := index[slot.Name]; seen {
				t.Slots[at].Required = t.Slots[at].Required || slot.Required
				if t.Slots[at].Hint == "" {
					t.Slots[at].Hint = slot.Hint
				}
			} else {
				index[slot.Name] = len(t.Slots)
				t.Slots = append(t.Slots, slot)
			}
			i += 2 + end + 2
		default:
			lit.WriteByte(line[i])
			i++
		}
	}
	flush()
	return pieces, nil
}

// parseSlot reads the inside of {{ }}.
func parseSlot(inner string) (occurrence, Slot, error) {
	spec, hint, _ := strings.Cut(inner, ":")
	spec = strings.TrimSpace(spec)
	occ := occurrence{}
	required := true
	if rest, ok := strings.CutPrefix(spec, "?"); ok {
		occ.dropLine, required, spec = true, false, rest
	}
	if rest, ok := strings.CutSuffix(spec, "?"); ok {
		required, spec = false, rest
	}
	if !slotNameRe.MatchString(spec) {
		return occ, Slot{}, fmt.Errorf("slot name %q: want [a-z][a-z0-9_.]*", spec)
	}
	occ.name = spec
	return occ, Slot{Name: spec, Required: required, Hint: strings.TrimSpace(hint)}, nil
}

// Render is the template with each slot of values filled and each other
// slot marked [[UNFILLED: name]]. A line with an unfilled {{?name}} slot
// is left out whole.
func (t *Template) Render(values map[string]string) string {
	var b strings.Builder
	for _, line := range t.lines {
		var out strings.Builder
		drop := false
		for _, p := range line {
			if p.slot == nil {
				out.WriteString(p.text)
				continue
			}
			if v, ok := values[p.slot.name]; ok {
				out.WriteString(v)
				continue
			}
			if p.slot.dropLine {
				drop = true
			}
			out.WriteString(UnfilledMarker(p.slot.name))
		}
		if !drop {
			b.WriteString(out.String())
		}
	}
	return b.String()
}

// normalize folds s for the quote check: lower case, every run of space
// one space, no edge space.
func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), unicode.IsSpace), " ")
}

// quoteMatches reports whether quote occurs in text after whitespace and
// case normalisation, and is long enough to support a value. It is an
// exact substring check: no fuzzy, number or date matching.
func quoteMatches(text, quote string) bool {
	q := normalize(quote)
	if len([]rune(q)) < minQuoteRunes {
		return false
	}
	return strings.Contains(normalize(text), q)
}
