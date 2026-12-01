package steps

import (
	"regexp"
	"strings"
)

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
