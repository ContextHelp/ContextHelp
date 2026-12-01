package compose

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// maxItemRunes bounds the text of one numbered statement in a prompt.
const maxItemRunes = 280

// item is a statement as the writer sees it: a number local to the call.
type item struct {
	n    int
	stmt consolidate.Statement
}

// promptInput is everything one writer call is built from.
type promptInput struct {
	Query    string
	Language string
	Spec     Spec
	// Sections the writer may name; for free-form structures it names its
	// own.
	Sections []SectionSpec
	Items    []item
	// Glossary maps an entity slug to its label in the output language.
	Glossary map[string]string
	// Max is how many statements the call may write.
	Max int
	// Focus names the group a hierarchical call covers.
	Focus string
	// Retry adds the stricter language instruction of the second attempt.
	Retry bool
	// Lead is true for the call that writes the lead from the groups'
	// statements.
	Lead bool
}

// writerPrompt builds the prompt of one call. The model gets numbered
// statements in their own languages and writes JSON; it is never asked for
// a quote, an offset or a credit.
func writerPrompt(in promptInput) string {
	lang := doclang.NameOf(in.Language)
	var b strings.Builder
	b.WriteString("You write part of a knowledge document from numbered statements. The statements come from sources in different languages.\n\n")
	fmt.Fprintf(&b, "Language: write every statement in %s, whatever the language of the numbered statement. Keep names, numbers, dates and units exactly as they are.\n", lang)
	if in.Retry {
		fmt.Fprintf(&b, "IMPORTANT: your previous answer was not in %s. Translate the meaning of each numbered statement into %s; do not copy sentences in another language.\n", lang, lang)
	}
	fmt.Fprintf(&b, "Question: %s\n", in.Query)
	fmt.Fprintf(&b, "Document: %s - %s.\n", in.Spec.Name, in.Spec.Intent)
	if in.Focus != "" {
		fmt.Fprintf(&b, "This call covers one part only: %s.\n", in.Focus)
	}
	b.WriteString("Sections you may use:\n")
	if in.Spec.FreeForm {
		fmt.Fprintf(&b, "- name the section yourself with a short label in %s: %s\n", lang, sectionHint(in.Spec))
	} else {
		for _, s := range in.Sections {
			fmt.Fprintf(&b, "- %s: %s\n", s.ID, s.Purpose)
		}
	}
	if len(in.Glossary) > 0 {
		fmt.Fprintf(&b, "Entity names in %s:", lang)
		first := true
		for _, label := range sortedValues(in.Glossary) {
			if !first {
				b.WriteString(";")
			}
			fmt.Fprintf(&b, " %s", label)
			first = false
		}
		b.WriteString("\n")
	}
	b.WriteString("\nNumbered statements:\n")
	for _, it := range in.Items {
		b.WriteString(itemLine(it))
		b.WriteString("\n")
	}
	b.WriteString("\nRules:\n")
	b.WriteString("- Reply with only a JSON array of objects {\"section\": \"<section>\", \"statement\": \"<one or two sentences>\", \"ids\": [<numbers>]}.\n")
	b.WriteString("- Every statement lists at least one number from the list and says only what those statements say. Do not add facts. Do not quote. Never write the numbers or the word \"statement\" in the text of a statement: the numbers go in \"ids\" only.\n")
	b.WriteString("- Keep only what answers the question or belongs to the document; leave out numbered statements about something else.\n")
	b.WriteString("- Each statement restates one numbered statement, or several that say the same thing; list at most three numbers, only those that state what you wrote. Never combine different facts or different subjects in one statement.\n")
	b.WriteString("- When numbered statements disagree, write one separate statement for each side with its own numbers; never say which one is right.\n")
	if in.Lead {
		b.WriteString("- Write the lead: one or two sentences that say what the topic is and what matters most.\n")
	}
	fmt.Fprintf(&b, "- Write at most %d statements, the most important first.\n", in.Max)
	return b.String()
}

func sectionHint(s Spec) string {
	switch s.Name {
	case Comparison:
		return "the aspect compared (height, cost, date...); one statement per subject under each aspect"
	case FAQ:
		return "the question, as a person would ask it; the statement is its answer"
	}
	return "the heading"
}

var (
	// statementRef matches a phrase that points a reader at the numbered
	// statements ("as stated in statements [1] and [10]"): numbers are for
	// the ids, not for the text.
	statementRef = regexp.MustCompile(`(?i)[,;]?\s*\(?\b(?:(?:as|comme)\s+)?(?:(?:stated|mentioned|noted|detailed|given|shown|described|indicated|reported|specified|indiqu\pL+|mentionn\pL+|pr\pL+cis\pL+)\s+(?:in|dans|par)|in|according\s+to|selon|see|voir|cf\.?)\s+(?:the\s+|les\s+|l'|la\s+|le\s+)?(?:numbered\s+)?(?:statements?|[ée]nonc\pL+|affirmations?)\s*\[?\d*\]?(?:\s*(?:,|and|et|&)\s*\[?\d+\]?)*\)?`)
	bareNumber   = regexp.MustCompile(`\s*\[\d+\]`)
)

// cleanStatement takes the pointers to numbered statements out of a
// written statement: the writer is told not to write them and sometimes
// does.
func cleanStatement(s string) string {
	s = statementRef.ReplaceAllString(s, "")
	s = bareNumber.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(strings.TrimRight(s, " ,;"))
}

// itemLine renders one numbered statement: its number, language and date,
// then its text.
func itemLine(it item) string {
	meta := []string{}
	if it.stmt.Lang != "" {
		meta = append(meta, it.stmt.Lang)
	}
	if it.stmt.AsOf != "" {
		meta = append(meta, it.stmt.AsOf)
	}
	text := truncateRunes(oneLine(it.stmt.Text), maxItemRunes)
	if len(meta) == 0 {
		return fmt.Sprintf("[%d] %s", it.n, text)
	}
	return fmt.Sprintf("[%d] (%s) %s", it.n, strings.Join(meta, ", "), text)
}

// estimateTokens is a cheap upper-ish estimate of the tokens of a prompt:
// three characters a token holds for the languages supported, text in
// Arabic included.
func estimateTokens(s string) int { return (utf8.RuneCountInString(s) + 2) / 3 }

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n])) + "…"
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// rawStatement is one statement of the writer's JSON, before the numbers
// are checked.
type rawStatement struct {
	Section   string          `json:"section"`
	Statement string          `json:"statement"`
	IDs       json.RawMessage `json:"ids"`
}

// writtenRaw is a parsed statement with its numbers read.
type writtenRaw struct {
	Section string
	Text    string
	Nums    []int
}

// parseReply reads the writer's reply: a JSON array, possibly fenced,
// wrapped in an object, or cut off after some complete objects. A reply
// that holds no statement is an error; a model that stops mid-array keeps
// what it finished.
func parseReply(reply string) ([]writtenRaw, error) {
	body := strings.TrimSpace(reply)
	if i := strings.Index(body, "```"); i >= 0 {
		body = stripFence(body)
	}
	var raws []rawStatement
	if err := json.Unmarshal([]byte(body), &raws); err != nil {
		var wrapped struct {
			Statements []rawStatement `json:"statements"`
		}
		if json.Unmarshal([]byte(body), &wrapped) == nil && len(wrapped.Statements) > 0 {
			raws = wrapped.Statements
		} else {
			raws = streamStatements(body)
		}
	}
	out := make([]writtenRaw, 0, len(raws))
	for _, r := range raws {
		text := strings.TrimSpace(r.Statement)
		if text == "" {
			continue
		}
		out = append(out, writtenRaw{Section: strings.TrimSpace(r.Section), Text: text, Nums: readNums(r.IDs)})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the reply holds no statement")
	}
	return out, nil
}

// stripFence returns the content of the first code fence of s.
func stripFence(s string) string {
	start := strings.Index(s, "```")
	rest := s[start+3:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 && !strings.ContainsAny(rest[:nl], "[{") {
		rest = rest[nl+1:]
	}
	if end := strings.Index(rest, "```"); end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}

// streamStatements reads the objects of the first JSON array one at a time,
// so a reply cut off mid-array keeps the objects it completed.
func streamStatements(body string) []rawStatement {
	i := strings.IndexByte(body, '[')
	if i < 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(body[i+1:])))
	var out []rawStatement
	for dec.More() {
		var r rawStatement
		if err := dec.Decode(&r); err != nil {
			break
		}
		out = append(out, r)
	}
	return out
}

// readNums reads the numbers of a statement: integers, numeric strings,
// "S3"-style strings, or one such value.
func readNums(raw json.RawMessage) []int {
	if len(raw) == 0 {
		return nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		list = []json.RawMessage{raw}
	}
	var out []int
	seen := map[int]bool{}
	for _, v := range list {
		var n int
		var f float64
		var s string
		switch {
		case json.Unmarshal(v, &f) == nil:
			n = int(f)
		case json.Unmarshal(v, &s) == nil:
			digits := strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return r
				}
				return -1
			}, s)
			if digits == "" {
				continue
			}
			n, _ = strconv.Atoi(digits)
		default:
			continue
		}
		if n > 0 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func sortedValues(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, k := range keys {
		if v := m[k]; v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
