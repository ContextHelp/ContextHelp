package steps

import (
	"regexp"
	"strings"
)

// thinkBlock is a reasoning model's visible chain of thought. It is not
// part of the answer and may hold braces, commas and any word.
var thinkBlock = regexp.MustCompile(`(?is)<think>.*?</think>`)

var (
	thinkOpen  = regexp.MustCompile(`(?i)^\s*<think>`)
	thinkClose = regexp.MustCompile(`(?i)</think>`)
)

// stripThink is reply without its reasoning blocks, whatever the case of
// the tags. A closing tag left over (nested blocks, or a reply whose
// opening tag the server dropped) ends the reasoning: only the text after
// the last one is kept. A block never closed (the reply was cut off while
// thinking) is reasoning only when it starts the reply, and takes the rest
// of it; a "<think>" anywhere else is text, such as a JSON value.
func stripThink(reply string) string {
	reply = thinkBlock.ReplaceAllString(reply, "")
	if locs := thinkClose.FindAllStringIndex(reply, -1); len(locs) > 0 {
		reply = reply[locs[len(locs)-1][1]:]
	}
	if thinkOpen.MatchString(reply) {
		return ""
	}
	return reply
}

// isNoAnswer reports whether s, a whole answer, says in words or
// punctuation that there is nothing: "none", "N/A", "[]", "-".
func isNoAnswer(s string) bool {
	s = normalizeAnswer(s)
	switch s {
	case "na", "no":
		return true
	}
	return isNoAnswerItem(s)
}

// noTagsSentence is a short sentence saying no tag fits: "No tags found.",
// "No relevant tags".
var noTagsSentence = regexp.MustCompile(`^no (relevant |suitable |applicable )?tags?( (found|identified|available|apply))?$`)

// isNoAnswerItem is isNoAnswer for one item of a list, where "na" and "no"
// may be real tags.
func isNoAnswerItem(s string) bool {
	s = normalizeAnswer(s)
	switch s {
	case "", "none", "n/a", "nil", "null", "[]", "{}", "-", "--", "—", "none found", "nothing":
		return true
	}
	return noTagsSentence.MatchString(s)
}

func normalizeAnswer(s string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(s), ".!\"'` "))
}
