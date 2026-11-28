package steps

import (
	"bytes"
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
)

var (
	// listMarkerRe matches a list marker, possibly behind blockquote markers.
	listMarkerRe  = regexp.MustCompile(`^[ \t]*(?:>[ \t]*)*(?:[-*+]|\d{1,9}[.)])[ \t]+$`)
	quoteMarkerRe = regexp.MustCompile(`^[ \t]*(?:>[ \t]?)+[ \t]*$`)
	// bareMarkerRe matches a line holding nothing but a list marker,
	// possibly behind blockquote markers.
	bareMarkerRe = regexp.MustCompile(`^[ \t]*(?:>[ \t]*)*(?:[-*+]|\d{1,9}[.)])[ \t]*$`)
)

func lineStart(b []byte, off int) int {
	return bytes.LastIndexByte(b[:off], '\n') + 1
}

// markerLineStart returns the start of the line holding node n's first
// byte (off) when the text before it is only a list or blockquote marker,
// and the whole line can go without changing the structure around it: the
// list item holds only n, or n opens its blockquote.
func markerLineStart(n ast.Node, b []byte, off int) (int, bool) {
	ls := lineStart(b, off)
	prefix := b[ls:off]
	switch {
	case listMarkerRe.Match(prefix):
		if li, ok := n.Parent().(*ast.ListItem); ok && li.ChildCount() == 1 {
			return ls, true
		}
	case quoteMarkerRe.Match(prefix):
		if _, ok := n.Parent().(*ast.Blockquote); ok && n.PreviousSibling() == nil {
			return ls, true
		}
	}
	return 0, false
}

// quoteDepth is the number of blockquote markers that open a line prefix.
func quoteDepth(prefix []byte) int {
	n, i := 0, 0
	for {
		j := i
		for j < len(prefix) && (prefix[j] == ' ' || prefix[j] == '\t') {
			j++
		}
		if j >= len(prefix) || prefix[j] != '>' {
			return n
		}
		n++
		i = j + 1
		if i < len(prefix) && prefix[i] == ' ' {
			i++
		}
	}
}

// skipQuote returns the offset after depth blockquote markers of the line
// starting at ls.
func skipQuote(b []byte, ls, depth int) int {
	p := ls
	for i := 0; i < depth; i++ {
		q := p
		for q < len(b) && (b[q] == ' ' || b[q] == '\t') {
			q++
		}
		if q >= len(b) || b[q] != '>' {
			return p
		}
		p = q + 1
		if p < len(b) && b[p] == ' ' {
			p++
		}
	}
	return p
}

// nextContentLine finds the first line at or after from that holds more
// than blockquote markers and blanks. It returns the line start and the
// offset of its first content byte, or -1.
func nextContentLine(b []byte, from, depth int) (ls, cs int) {
	for q := from; q < len(b); {
		eol := len(b)
		if i := bytes.IndexByte(b[q:], '\n'); i >= 0 {
			eol = q + i
		}
		c := skipQuote(b, q, depth)
		if c > eol {
			c = eol
		}
		if len(bytes.TrimSpace(b[c:eol])) != 0 {
			for b[c] == ' ' || b[c] == '\t' {
				c++
			}
			return q, c
		}
		q = eol + 1
	}
	return -1, -1
}

func lineEnd(b []byte, off int) int {
	if i := bytes.IndexByte(b[off:], '\n'); i >= 0 {
		return off + i
	}
	return len(b)
}

// pullMap records the children pulled up onto a marker line, each with the
// range of the marker's line it was pulled onto: from the line start to the
// end of the marker and what the first child left there.
type pullMap map[ast.Node][2]int

func (p pullMap) has(n ast.Node) bool { _, ok := p[n]; return ok }

// listItemTail handles a list item whose first child n lost all its text
// but has more children. The next child's first line moves up onto the
// marker line (keeping its later lines' indentation), so the item is never
// left holding a bare marker. A thematic break between them goes: pulled
// onto the marker it would turn the line into a rule and end the list. An
// indented code block cannot start there without shifting the item's
// indentation, so it becomes a fenced block with the same body. off is
// where n starts, end where it ends. The child pulled up is recorded in
// pulled: an HTML block writes its text after the marker, and a child that
// is emptied itself hands on to the one after it.
func listItemTail(n ast.Node, b []byte, off, end int, pulled pullMap) []textEdit {
	next := n.NextSibling()
	prefix := b[lineStart(b, off):off]
	if next == nil || (!pulled.has(n) && !listMarkerRe.Match(prefix)) {
		return nil
	}
	if _, ok := n.Parent().(*ast.ListItem); !ok {
		return nil
	}
	eol := end // the newline that ends n's last line
	if eol > 0 && b[eol-1] == '\n' {
		eol--
	} else if i := bytes.IndexByte(b[eol:], '\n'); i >= 0 {
		eol += i
	} else {
		return nil
	}
	depth := quoteDepth(prefix)
	marker := [2]int{lineStart(b, off), off}
	if p, ok := pulled[n]; ok {
		marker = p
	}
	q := eol + 1
	for {
		ls, cs := nextContentLine(b, q, depth)
		if ls < 0 {
			return nil
		}
		if _, ok := next.(*ast.ThematicBreak); ok {
			stop := lineEnd(b, ls) // end of the dropped break
			q = stop + 1
			if next = next.NextSibling(); next == nil {
				// nothing but breaks follow: drop them and the marker
				return []textEdit{{eol, stop, ""}, {marker[0], marker[1], ""}}
			}
			continue
		}
		return pullUp(next, b, eol, cs, depth, pulled, marker)
	}
}

// pullUp moves child next, whose first content byte is at cs, onto the line
// ending at eol.
func pullUp(next ast.Node, b []byte, eol, cs, depth int, pulled pullMap, marker [2]int) []textEdit {
	if cb, ok := next.(*ast.CodeBlock); ok {
		if e, ok := indentedCodeToFence(cb, b, eol, depth); ok {
			return []textEdit{e}
		}
		return nil
	}
	pulled[next] = marker
	return []textEdit{{eol, cs, ""}}
}

// indentedCodeToFence rewrites the indented code block cb, placed after the
// newline at eol, as a fenced block on the marker line. The body is kept
// byte for byte; each line carries the item's indentation and the
// blockquote markers of depth.
func indentedCodeToFence(cb *ast.CodeBlock, b []byte, eol, depth int) (textEdit, bool) {
	l := cb.Lines()
	if l.Len() == 0 {
		return textEdit{}, false
	}
	first := l.At(0)
	fls := lineStart(b, first.Start)
	after := skipQuote(b, fls, depth)
	// the code's own indentation is its last four columns; what precedes it
	// is the item's indentation, kept byte for byte
	lead := b[after:first.Start]
	var itemIndent string
	switch {
	case bytes.HasSuffix(lead, []byte("    ")):
		itemIndent = string(lead[:len(lead)-4])
	case bytes.HasSuffix(lead, []byte("\t")):
		itemIndent = string(lead[:len(lead)-1])
	default:
		return textEdit{}, false
	}
	quote := string(b[fls:after])
	var body strings.Builder
	for i := 0; i < l.Len(); i++ {
		seg := l.At(i)
		body.Write(seg.Value(b))
	}
	code := strings.TrimRight(body.String(), "\n")
	fence := "```"
	for strings.Contains(code, fence) {
		fence += "`"
	}
	pad := quote + itemIndent
	rows := strings.Split(code, "\n")
	for i, r := range rows {
		if r != "" {
			rows[i] = pad + r
		} else {
			rows[i] = strings.TrimRight(quote, " ")
		}
	}
	repl := fence + "\n" + strings.Join(rows, "\n") + "\n" + pad + fence
	stop := l.At(l.Len() - 1).Stop
	if stop > 0 && b[stop-1] == '\n' {
		repl += "\n"
	}
	return textEdit{eol, stop, repl}, true
}
