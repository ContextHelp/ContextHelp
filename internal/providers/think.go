package providers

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

// StripThink is reply without its reasoning blocks, whatever the case of
// the tags. A closing tag left over (nested blocks, or a reply whose
// opening tag the server dropped) ends the reasoning: only the text after
// the last one is kept. A block never closed (the reply was cut off while
// thinking) is reasoning only when it starts the reply, and takes the rest
// of it; a "<think>" anywhere else is text, such as a JSON value.
func StripThink(reply string) string { return stripThinkBefore(reply, "") }

// StripThinkJSON is StripThink for a reply that holds a JSON object: a
// leftover closing tag ends the reasoning only ahead of the first "{".
// One after it is text inside the JSON, such as a value naming the tag.
func StripThinkJSON(reply string) string { return stripThinkBefore(reply, "{") }

// stripThinkBefore strips reasoning as StripThink does, taking a leftover
// closing tag only ahead of the first stop ("" for none).
func stripThinkBefore(reply, stop string) string {
	reply = thinkBlock.ReplaceAllString(reply, "")
	limit := len(reply)
	if i := strings.Index(reply, stop); stop != "" && i >= 0 {
		limit = i
	}
	cut := -1
	for _, loc := range thinkClose.FindAllStringIndex(reply, -1) {
		if loc[0] < limit {
			cut = loc[1]
		}
	}
	if cut >= 0 {
		reply = reply[cut:]
	}
	if thinkOpen.MatchString(reply) {
		return ""
	}
	return reply
}
