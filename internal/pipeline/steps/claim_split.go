package steps

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// claimWindow is a stretch of an object's text the claim extractor reads
// in one model call: byte offsets into RawContent, end exclusive.
type claimWindow struct {
	start, end int
}

// claimWindows cuts text into windows of about size characters. A window
// ends, in order of preference, before a markdown heading, after a blank
// line, after a line break, after a sentence end, after a space, and only
// then mid-word; a cut never falls inside a character. Windows that hold
// no more than a few characters of text are left out.
func claimWindows(text string, size int) []claimWindow {
	var out []claimWindow
	for pos := 0; pos < len(text); {
		end := advanceRunes(text, pos, size)
		if end < len(text) {
			end = claimCut(text, pos, end)
		}
		if len(strings.TrimSpace(text[pos:end])) >= minWindowText {
			out = append(out, claimWindow{start: pos, end: end})
		}
		pos = end
	}
	return out
}

// minWindowText is the least trimmed text a window needs to be read.
const minWindowText = 40

// advanceRunes is the byte offset n characters after from, or len(text).
func advanceRunes(text string, from, n int) int {
	i := from
	for ; n > 0 && i < len(text); n-- {
		_, w := utf8.DecodeRuneInString(text[i:])
		i += w
	}
	return i
}

// sentenceEnd matches a sentence-final mark followed by white space, or
// the CJK full stop.
var sentenceEnd = regexp.MustCompile(`[.!?…][\s"')\]»”]|。`)

// claimCut is where the window of text starting at pos and reaching at
// most end is cut: the best break in its second half, else the first
// third, else end.
func claimCut(text string, pos, end int) int {
	span := text[pos:end]
	third, half := len(span)/3, len(span)/2
	if i := strings.LastIndex(span[third:], "\n#"); i >= 0 {
		return pos + third + i + 1
	}
	for _, sep := range []string{"\n\n", "\n"} {
		if i := strings.LastIndex(span[half:], sep); i >= 0 {
			return pos + half + i + len(sep)
		}
	}
	if locs := sentenceEnd.FindAllStringIndex(span[half:], -1); len(locs) > 0 {
		last := locs[len(locs)-1]
		// The mark itself is ASCII or whole characters: cut after it.
		return pos + half + last[0] + markLen(span[half+last[0]:])
	}
	if i := strings.LastIndex(span[half:], " "); i >= 0 {
		return pos + half + i + 1
	}
	return end
}

// markLen is the byte length of the sentence-final mark that starts s.
func markLen(s string) int {
	_, w := utf8.DecodeRuneInString(s)
	return w
}

// locateQuote finds quote in window and returns its byte offsets in
// window. exact is true when the quote is there character for character;
// otherwise it is found only with its runs of white space read as one
// another's equal (a line break the model joined with a space), and the
// offsets then bound the text as the window holds it. ok is false when
// the quote is not in window either way: a paraphrase.
func locateQuote(window, quote string) (start, end int, exact, ok bool) {
	if quote == "" {
		return 0, 0, false, false
	}
	if i := strings.Index(window, quote); i >= 0 {
		return i, i + len(quote), true, true
	}
	words := strings.Fields(quote)
	if len(words) < 2 {
		return 0, 0, false, false
	}
	parts := make([]string, len(words))
	for i, w := range words {
		parts[i] = regexp.QuoteMeta(w)
	}
	re, err := regexp.Compile(strings.Join(parts, `\s+`))
	if err != nil {
		return 0, 0, false, false
	}
	loc := re.FindStringIndex(window)
	if loc == nil {
		return 0, 0, false, false
	}
	return loc[0], loc[1], false, true
}
