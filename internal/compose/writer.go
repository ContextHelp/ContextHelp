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
	// Subjects are the names of the things a comparison sets side by side.
	Subjects []string
	// Disagree and Updated are the words, in the output language, that
	// open a statement about sources that disagree or a value a later
	// source replaced: the renderer's own markers, so the document says it
	// in words the reader and the code share.
	Disagree, Updated string
	// Derived is true for a call that writes from statements already
	// written (a difference of two figures holds a figure neither has).
	Derived bool
	// Relations is true for the call that only looks for statements that
	// disagree or replace one another: it may answer with none.
	Relations bool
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
	for _, sec := range in.Sections {
		if sec.Free {
			fmt.Fprintf(&b, "- name the section yourself with a label of one to three words in %s for the aspect (%s), at most 6 labels, the same label for the same aspect; %s\n", lang, sectionHint(in.Spec), sec.Purpose)
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", sec.ID, sec.Purpose)
	}
	if len(in.Subjects) > 0 {
		fmt.Fprintf(&b, "Subjects compared: %s. Under each aspect write at most two statements per subject, each naming its subject in the sentence.\n", strings.Join(in.Subjects, "; "))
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
	if in.Disagree != "" {
		fmt.Fprintf(&b, "- When numbered statements give different values for the same thing, write one statement that begins with \"%s:\" and states each value, listing the numbers of every side; never say which one is right.\n", in.Disagree)
	}
	if in.Updated != "" {
		fmt.Fprintf(&b, "- When a later numbered statement replaces an earlier value, write one statement that begins with \"%s\" and states the earlier value, the new value and when, listing both numbers.\n", in.Updated)
	}
	if in.Relations {
		b.WriteString("- Compare only numbered statements about the same thing, the same kind of figure of the same subject. Reply with [] when none disagree or replace one another.\n")
	}
	if in.Lead {
		b.WriteString("- Write the lead: one or two sentences that say what the topic is and what matters most.\n")
	}
	fmt.Fprintf(&b, "- Write at most %d statements, the most important first.\n", in.Max)
	return b.String()
}

func sectionHint(s Spec) string {
	switch s.Name {
	case Comparison:
		return "the aspect compared: height, cost, date"
	case FAQ:
		return "the question, as a person would ask it; the statement is its answer"
	}
	return "size, history, people, figures"
}

var (
	// statementRef matches a phrase that points a reader at the numbered
	// statements ("as stated in statements [1] and [10]"): numbers are for
	// the ids, not for the text.
	statementRef = regexp.MustCompile(`(?i)[,;]?\s*\(?\b(?:(?:as|comme)\s+)?(?:(?:stated|mentioned|noted|detailed|given|shown|described|indicated|reported|specified|indiqu\pL+|mentionn\pL+|pr\pL+cis\pL+)\s+(?:in|dans|par)|in|according\s+to|selon|see|voir|cf\.?)\s+(?:the\s+|les\s+|l'|la\s+|le\s+)?(?:numbered\s+)?(?:statements?|[ée]nonc\pL+|affirmations?)\s*\[?\d*\]?(?:\s*(?:,|and|et|&)\s*\[?\d+\]?)*\)?`)
	bareNumber   = regexp.MustCompile(`\s*\[\d+\]`)
	// sourceRef matches "as stated in source 12", "(statement 11)", "by source
	// 5 and confirmed in source 8" and a bare "(32)": a model that writes
	// the numbers it was told to leave to the ids.
	sourceRef = regexp.MustCompile(`(?i)\s*[,;(]?\s*(?:(?:as\s+)?(?:(?:stated|noted|confirmed|reported|mentioned|indicated|given|shown|and\s+confirmed)\s+)*(?:in|by|from|per)\s+)?\(?\b(?:statements?|sources?|[ée]nonc\pL+)\s*#?\d+(?:\s*(?:,|and|et|&)\s*#?\d+)*\)?(?:\s+and\s+confirmed\s+(?:in|by)\s+\(?(?:statements?|sources?)\s*\d+\)?)?`)
	// sourceClause matches a clause that only points at numbered statements:
	// "; statements [5] and [12] describe this change".
	sourceClause = regexp.MustCompile(`(?i)\s*[;,]?\s*(?:the\s+)?(?:statements?|sources?)\s*(?:\[?\d+\]?\s*(?:,|and|et|&)?\s*)+(?:show|describe|state|compare|provide|indicate|confirm|support|give|report)s?\b[^.;]*`)
	parenNumber  = regexp.MustCompile(`\s*\(\s*\d{1,3}(?:\s*(?:,|and|et|&)\s*\d{1,3})*\s*\)`)
)

// danglingEnd matches the conjunction a pointer left at the end of a sentence
// once it was taken out: "..., as" and "..., as.".
var danglingEnd = regexp.MustCompile(`(?i)[,;]?\s+(?:as|and|while|but|with|since|because)\s*([.]?)$`)

// cleanStatement takes the pointers to numbered statements out of a
// written statement: the writer is told not to write them and sometimes
// does.
func cleanStatement(s string) string {
	s = sourceClause.ReplaceAllString(s, "")
	s = statementRef.ReplaceAllString(s, "")
	s = sourceRef.ReplaceAllString(s, "")
	s = parenNumber.ReplaceAllString(s, "")
	s = bareNumber.ReplaceAllString(s, "")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimSpace(strings.TrimRight(s, " ,;"))
	if danglingEnd.MatchString(s) {
		s = danglingEnd.ReplaceAllString(s, "$1")
		s = strings.TrimSpace(strings.TrimRight(s, " ,;"))
	}
	return s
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
