package steps

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/ast"
)

// readmeNoiseHeadings are normalised heading texts (see normalizeHeading)
// whose section carries no knowledge about the project. "support <repo
// name>" is noise too; the name comes from the caller.
var readmeNoiseHeadings = map[string]bool{
	"sponsors": true, "sponsor": true, "backers": true, "supporters": true,
	"community": true, "license": true, "contributing": true,
	"contributors": true, "star history": true, "stargazers": true,
	"support": true, "support us": true, "support the project": true,
	"support this project": true, "support development": true,
	"acknowledgements": true, "acknowledgments": true, "code of conduct": true,
}

// normalizeHeading lowercases s and turns everything but letters and digits
// (punctuation, emoji, markup) into single spaces.
func normalizeHeading(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			sb.WriteRune(unicode.ToLower(r))
		} else {
			sb.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

type readmeHeading struct {
	level      int
	start, end int // line range of the heading itself, end exclusive
	title      string
}

type readmeRefDef struct {
	first, last int // line range
	label       string
}

// restructureREADME drops noise and empty sections and unused link
// reference definitions, and collapses blank runs, working on whole lines.
// Lines of code blocks are never altered. The first heading of the
// document, when level 1, is the title and never noise.
func restructureREADME(src, repoName string) string {
	sc := scanREADME(src)
	deleted := make([]bool, len(sc.lines))
	sc.dropNoise(deleted, repoName)
	isDef := settleRefDefs(sc.defs, sc.lines, sc.protected, deleted)
	// each drop can leave work for the others: a section emptied by a
	// dropped rule or contents item, a rule left by a dropped section
	for n := -1; n != countTrue(deleted); {
		n = countTrue(deleted)
		sc.dropTOCItems(deleted)
		sc.dropEmptyTables(deleted)
		sc.dropEmpty(deleted, isDef)
		sc.dropRules(deleted)
	}
	return emitREADMELines(sc.lines, sc.protected, deleted)
}

// readmeScan is the line-level structure of a README.
type readmeScan struct {
	lines     []string
	starts    []int  // byte offset of each line
	protected []bool // lines of code blocks
	heads     []readmeHeading
	ends      []int // ends[i]: first heading after i at the same or a higher level
	defs      []readmeRefDef
	under     map[int]bool // setext underline lines
}

func scanREADME(src string) *readmeScan {
	b := []byte(src)
	sc := &readmeScan{lines: strings.Split(src, "\n"), under: map[int]bool{}}
	sc.starts = make([]int, len(sc.lines))
	for i, off := 0, 0; i < len(sc.lines); i++ {
		sc.starts[i] = off
		off += len(sc.lines[i]) + 1
	}
	sc.protected = make([]bool, len(sc.lines))
	doc := parseMarkdown(b)
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			sc.visit(n, doc, b)
		}
		return ast.WalkContinue, nil
	})
	sc.ends = make([]int, len(sc.heads))
	for i := range sc.heads {
		sc.ends[i] = len(sc.heads)
		for j := i + 1; j < len(sc.heads); j++ {
			if sc.heads[j].level <= sc.heads[i].level {
				sc.ends[i] = j
				break
			}
		}
	}
	return sc
}

func (sc *readmeScan) lineOf(off int) int {
	return sort.Search(len(sc.starts), func(i int) bool { return sc.starts[i] > off }) - 1
}

// bound is the first line of heading j, or the line count.
func (sc *readmeScan) bound(j int) int {
	if j < len(sc.heads) {
		return sc.heads[j].start
	}
	return len(sc.lines)
}

func markLines(flags []bool, from, to int) {
	for i := max(from, 0); i < to && i < len(flags); i++ {
		flags[i] = true
	}
}

func (sc *readmeScan) visit(n ast.Node, doc ast.Node, b []byte) {
	switch v := n.(type) {
	case *ast.FencedCodeBlock:
		sc.markFence(v)
	case *ast.CodeBlock:
		if l := v.Lines(); l.Len() > 0 {
			markLines(sc.protected, sc.lineOf(l.At(0).Start), sc.lineOf(l.At(l.Len()-1).Stop-1)+1)
		}
	case *ast.LinkReferenceDefinition:
		if l := v.Lines(); l.Len() > 0 {
			sc.defs = append(sc.defs, readmeRefDef{
				first: sc.lineOf(l.At(0).Start),
				last:  sc.lineOf(l.At(l.Len()-1).Stop - 1),
				label: normalizeRefLabel(string(v.Label)),
			})
		}
	case *ast.Heading:
		sc.addHeading(v, doc, b)
	}
}

// markFence protects a fenced block with its fence lines.
func (sc *readmeScan) markFence(v *ast.FencedCodeBlock) {
	l := v.Lines()
	if l.Len() == 0 {
		return
	}
	first, last := sc.lineOf(l.At(0).Start), sc.lineOf(l.At(l.Len()-1).Stop-1)
	if last+1 < len(sc.lines) && isFenceLine(sc.lines[last+1]) {
		last++
	}
	markLines(sc.protected, first-1, last+1)
}

// addHeading records a top-level heading, and notes the underline of every
// setext heading.
func (sc *readmeScan) addHeading(v *ast.Heading, doc ast.Node, b []byte) {
	l := v.Lines()
	if l.Len() == 0 {
		return
	}
	li := sc.lineOf(l.At(0).Start)
	end := li + 1
	if !readmeATXLikeRe.MatchString(sc.lines[li]) {
		end = li + l.Len() + 1 // setext: text lines and underline
		sc.under[end-1] = true
	}
	if v.Parent() != doc {
		return
	}
	sc.heads = append(sc.heads, readmeHeading{v.Level, li, end, headingText(v, b)})
}

// dropNoise marks the sections of noise headings as deleted.
func (sc *readmeScan) dropNoise(deleted []bool, repoName string) {
	repoNorm := normalizeHeading(repoName)
	for i, h := range sc.heads {
		if i == 0 && h.level == 1 {
			continue
		}
		norm := normalizeHeading(h.title)
		if readmeNoiseHeadings[norm] || (repoNorm != "" && norm == "support "+repoNorm) {
			markLines(deleted, h.start, sc.bound(sc.ends[i]))
		}
	}
}

// dropEmpty marks sections with no content of their own and no non-empty
// subsection as deleted. Referenced definitions in such a section stay;
// only the heading and blank lines go.
func (sc *readmeScan) dropEmpty(deleted, isDef []bool) {
	own := make([]bool, len(sc.heads))
	for i, h := range sc.heads {
		if !deleted[h.start] {
			own[i] = sc.hasOwnContent(h, sc.bound(i+1), deleted, isDef)
		}
	}
	for i, h := range sc.heads {
		if deleted[h.start] || anyTrue(own[i:sc.ends[i]]) {
			continue
		}
		markLines(deleted, h.start, h.end)
		for l := h.end; l < sc.bound(i+1); l++ {
			if !isDef[l] {
				deleted[l] = true
			}
		}
	}
}

func (sc *readmeScan) hasOwnContent(h readmeHeading, bound int, deleted, isDef []bool) bool {
	for l := h.end; l < bound; l++ {
		if !deleted[l] && !isDef[l] && strings.TrimSpace(sc.lines[l]) != "" {
			return true
		}
	}
	return false
}

func countTrue(flags []bool) int {
	n := 0
	for _, f := range flags {
		if f {
			n++
		}
	}
	return n
}

func anyTrue(flags []bool) bool {
	for _, f := range flags {
		if f {
			return true
		}
	}
	return false
}

// emitREADMELines joins the kept lines: trailing space trimmed outside
// code, blank runs collapsed, and a blank line before a bare list marker
// that would otherwise read as a setext underline.
func emitREADMELines(lines []string, protected, deleted []bool) string {
	var out []string
	pendingBlank := false
	gap := false // a line went since the last one kept
	for i, ln := range lines {
		if deleted[i] {
			gap = true
			continue
		}
		if !protected[i] {
			if ln = strings.TrimRight(ln, " \t\r"); ln == "" {
				pendingBlank = true
				continue
			}
		}
		switch {
		case pendingBlank && len(out) > 0:
			out = append(out, "")
		case gap && !protected[i] && readmeSetextLikeRe.MatchString(ln) && len(out) > 0 && out[len(out)-1] != "":
			out = append(out, "") // the lines between went: "---" must not turn the text above into a heading
		case !protected[i] && bareMarkerRe.MatchString(ln) && len(out) > 0 && out[len(out)-1] != "":
			out = append(out, quoteOnly(ln))
		}
		pendingBlank, gap = false, false
		out = append(out, ln)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

func normalizeRefLabel(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// settleRefDefs keeps a link reference definition when the prose that
// survives mentions its label as "[label]", wherever the definition sits
// (even inside a dropped section), and deletes it otherwise. It returns the
// definition lines.
func settleRefDefs(defs []readmeRefDef, lines []string, protected, deleted []bool) (isDef []bool) {
	isDef = make([]bool, len(lines))
	for _, d := range defs {
		for i := max(d.first, 0); i <= d.last && i < len(lines); i++ {
			isDef[i] = true
		}
	}
	var rest strings.Builder
	for i, ln := range lines {
		if !deleted[i] && !protected[i] && !isDef[i] {
			rest.WriteString(ln + " ")
		}
	}
	prose := normalizeRefLabel(rest.String())
	for _, d := range defs {
		used := d.label != "" && strings.Contains(prose, "["+d.label+"]")
		for i := max(d.first, 0); i <= d.last && i < len(lines); i++ {
			deleted[i] = !used
		}
	}
	return isDef
}

func isFenceLine(l string) bool {
	l = strings.TrimSpace(l)
	return strings.HasPrefix(l, "```") || strings.HasPrefix(l, "~~~")
}

// headingText is the text of a heading, the lines of a setext heading
// joined by a space.
func headingText(h *ast.Heading, b []byte) string {
	var sb strings.Builder
	_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := n.(*ast.Text); ok && entering {
			sb.Write(t.Segment.Value(b))
			if t.SoftLineBreak() || t.HardLineBreak() {
				sb.WriteByte(' ')
			}
		}
		return ast.WalkContinue, nil
	})
	return sb.String()
}

var quoteLeadRe = regexp.MustCompile(`^(?:[ \t]*>[ \t]?)*`)

// quoteOnly is the blockquote markers of a line, without its content: the
// blank line that keeps a quote going.
func quoteOnly(ln string) string {
	return strings.TrimRight(quoteLeadRe.FindString(ln), " \t")
}

var (
	readmeRuleRe    = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	readmeTableSep  = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
	readmeEmptyRow  = regexp.MustCompile(`^[ \t]*\|(?:[ \t]*\|)+[ \t]*$`)
	listItemRe      = regexp.MustCompile(`^[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]`)
	readmeTOCItemRe = regexp.MustCompile(`^[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+\[[^\[\]]*\]\(#([^()\s]+)\)[ \t]*$`)
)

// githubSlug is the anchor GitHub gives a heading.
func githubSlug(title string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r == ' ':
			sb.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// live reports whether line i is kept text outside code and not blank.
func (sc *readmeScan) live(i int, deleted []bool) bool {
	return !deleted[i] && (sc.protected[i] || strings.TrimSpace(sc.lines[i]) != "")
}

// dropTOCItems deletes list items that are nothing but a link to the
// heading of a section already deleted.
func (sc *readmeScan) dropTOCItems(deleted []bool) {
	gone := map[string]bool{}
	for _, h := range sc.heads {
		if deleted[h.start] {
			gone[githubSlug(h.title)] = true
		}
	}
	if len(gone) == 0 {
		return
	}
	for i, ln := range sc.lines {
		if m := readmeTOCItemRe.FindStringSubmatch(ln); m != nil && !deleted[i] && !sc.protected[i] && gone[strings.ToLower(m[1])] && sc.itemEnds(i, deleted) {
			deleted[i] = true
		}
	}
}

// itemEnds reports whether the line after the list item on line i cannot
// continue it as a lazy paragraph line: blank, another item, deeper
// indented, or a block that interrupts a paragraph.
func (sc *readmeScan) itemEnds(i int, deleted []bool) bool {
	j := i + 1
	for j < len(sc.lines) && deleted[j] {
		j++
	}
	if j >= len(sc.lines) {
		return true
	}
	ln := sc.lines[j]
	indent := len(ln) - len(strings.TrimLeft(ln, " \t"))
	own := len(sc.lines[i]) - len(strings.TrimLeft(sc.lines[i], " \t"))
	switch {
	case sc.protected[j], strings.TrimSpace(ln) == "", indent > own:
		return true
	}
	return bareMarkerRe.MatchString(ln) || listItemRe.MatchString(ln) || readmeATXLikeRe.MatchString(ln) ||
		readmeFenceLikeRe.MatchString(ln) || readmeRuleRe.MatchString(ln) || strings.HasPrefix(strings.TrimLeft(ln, " "), ">")
}

// dropEmptyTables deletes the body rows of a pipe table whose cells are all
// empty (images and badges went), and the whole table when its header is
// empty too and no row is left.
func (sc *readmeScan) dropEmptyTables(deleted []bool) {
	for i := 0; i+1 < len(sc.lines); i++ {
		if !sc.tableStart(i, deleted) {
			continue
		}
		last := i + 1
		var rows []int
		for j := i + 2; j < len(sc.lines) && sc.live(j, deleted) && !sc.protected[j] && strings.Contains(sc.lines[j], "|"); j++ {
			last = j
			rows = append(rows, j)
		}
		kept := 0
		for _, j := range rows {
			if readmeEmptyRow.MatchString(sc.lines[j]) {
				deleted[j] = true
			} else {
				kept++
			}
		}
		if kept == 0 && readmeEmptyRow.MatchString(sc.lines[i]) {
			markLines(deleted, i, i+2)
		}
		i = last
	}
}

func (sc *readmeScan) tableStart(i int, deleted []bool) bool {
	return !deleted[i] && !deleted[i+1] && !sc.protected[i] && !sc.protected[i+1] &&
		strings.HasPrefix(strings.TrimLeft(sc.lines[i], " \t"), "|") &&
		strings.Contains(sc.lines[i+1], "-") && strings.Contains(sc.lines[i+1], "|") &&
		readmeTableSep.MatchString(sc.lines[i+1])
}

// dropRules deletes thematic breaks that lead nothing: at the start or the
// end of the document, or right after another one, once dropped sections
// are gone.
func (sc *readmeScan) dropRules(deleted []bool) {
	isRule := func(i int) bool {
		return !sc.protected[i] && !sc.under[i] && readmeRuleRe.MatchString(sc.lines[i])
	}
	for changed := true; changed; {
		changed = false
		prev := -1
		for i := range sc.lines {
			if !sc.live(i, deleted) {
				continue
			}
			if isRule(i) && (prev < 0 || isRule(prev) || sc.nextLive(i, deleted) < 0) {
				deleted[i], changed = true, true
				continue
			}
			prev = i
		}
	}
}

func (sc *readmeScan) nextLive(i int, deleted []bool) int {
	for j := i + 1; j < len(sc.lines); j++ {
		if sc.live(j, deleted) {
			return j
		}
	}
	return -1
}
