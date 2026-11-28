package steps

import (
	"regexp"
	"strings"
)

// thinkBlock is a reasoning model's visible chain of thought. It is not
// part of the answer and may hold braces, commas and any word.
var thinkBlock = regexp.MustCompile(`(?s)<think>.*?</think>`)

// stripThink is reply without its reasoning blocks. A block never closed
// (the reply was cut off while thinking) takes the rest of the reply with
// it.
func stripThink(reply string) string {
	reply = thinkBlock.ReplaceAllString(reply, "")
	if i := strings.Index(reply, "<think>"); i >= 0 {
		reply = reply[:i]
	}
	return reply
}

// isNoAnswer reports whether s, one answer or one list item, says in words
// or punctuation that there is nothing: "none", "N/A", "[]", "-".
func isNoAnswer(s string) bool {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), ".!\"'` "))
	switch s {
	case "", "none", "n/a", "na", "nil", "null", "no", "[]", "{}", "-", "--", "—", "none found", "no tags", "nothing":
		return true
	}
	return false
}
