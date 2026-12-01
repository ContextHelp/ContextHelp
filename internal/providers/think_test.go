package providers

import (
	"strings"
	"testing"
)

func TestStripThink(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"closed block", "<think>a, b</think>answer", "answer"},
		{"upper case", "<THINK>a</THINK>answer", "answer"},
		{"mixed case", "<Think>a</tHink>answer", "answer"},
		{"multiple blocks", "<think>a</think>x<think>b</think>y", "xy"},
		{"multiple upper case blocks", "<THINK>a</THINK>x<Think>b</Think>y", "xy"},
		{"nested blocks", "<think>a<think>b</think>c</think>answer", "answer"},
		{"unclosed at start", "  <think>still thinking {", ""},
		{"unclosed at start after a block", "<think>a</think>\n<think>cut", ""},
		{"literal tag inside text", `{"summary":"about <think> tags"}`, `{"summary":"about <think> tags"}`},
		{"close with no open", "reasoning here</think>answer", "answer"},
		{"several closes with no open", "a</think>b</think>answer", "answer"},
		{"no tags", "plain answer", "plain answer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := StripThink(c.in)
			if strings.TrimSpace(got) != c.want {
				t.Errorf("StripThink(%q) = %q, want %q", c.in, got, c.want)
			}
			if strings.Contains(strings.ToLower(got), "think>") && !strings.Contains(c.want, "think>") {
				t.Errorf("StripThink(%q) = %q left a stray tag", c.in, got)
			}
		})
	}
}

// For a JSON reply a leftover "</think>" ends the reasoning only ahead of
// the first "{": after it, the tag is text inside the JSON.
func TestStripThinkJSON(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"close before the object", "reasoning</think>{\"a\":1}", `{"a":1}`},
		{"several closes before the object", "a</think>b</think>{\"a\":1}", `{"a":1}`},
		{"close inside a value", `{"summary":"closing </think> tags"}`, `{"summary":"closing </think> tags"}`},
		{"close before and inside", `r</think>{"s":"x </think> y"}`, `{"s":"x </think> y"}`},
		{"closed block", "<think>a {b}</think>{\"a\":1}", `{"a":1}`},
		{"unclosed at start", "<think>still thinking {", ""},
		{"no object", "reasoning</think>answer", "answer"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := strings.TrimSpace(StripThinkJSON(c.in)); got != c.want {
				t.Errorf("StripThinkJSON(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
