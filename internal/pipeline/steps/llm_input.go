package steps

import "unicode/utf8"

// Model input caps: how many bytes of an object's text one tagger or
// entity-extractor model call is sent, after the instruction. A cut
// never splits a UTF-8 sequence (cutUTF8).
const (
	TaggerLLMInputBytes = 1000
	EntityLLMInputBytes = 2000
	// TaggerLLMMinBytes and EntityLLMMinBytes are the shortest text the
	// tagger and the extractor ask the model about.
	TaggerLLMMinBytes = 100
	EntityLLMMinBytes = 50
)

// cutUTF8 is s cut to at most n bytes, backed off to a rune start.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
