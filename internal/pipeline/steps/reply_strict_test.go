package steps

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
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
			got := stripThink(c.in)
			if strings.TrimSpace(got) != c.want {
				t.Errorf("stripThink(%q) = %q, want %q", c.in, got, c.want)
			}
			if strings.Contains(strings.ToLower(got), "think>") && !strings.Contains(c.want, "think>") {
				t.Errorf("stripThink(%q) = %q left a stray tag", c.in, got)
			}
		})
	}
}

// JSON whose values hold a literal "<think>" still parses: the tag is
// reasoning only when it starts the reply.
func TestReplyStrict_LiteralThinkInJSONValue(t *testing.T) {
	t.Run("graph_extractor", func(t *testing.T) {
		out, err := runRecorded(t, NewGraphExtractorWithLLM(replyLLM{`{"summary":"about <think> tags","topics":["ledger"]}`}))
		if err != nil {
			t.Fatalf("reported %v, want a usable reply", err)
		}
		var summary bool
		for _, n := range out.Graph.Nodes {
			summary = summary || (n.NodeType == storage.NodeTypeSummary && n.Label == "about <think> tags")
		}
		if !summary {
			t.Errorf("no summary node from the answer: %+v", out.Graph.Nodes)
		}
	})
	t.Run("structured_metadata", func(t *testing.T) {
		out, err := runRecorded(t, NewStructuredMetadataExtractorWithLLM(replyLLM{`{"type":"decision","topics":["<think> tags"],"source_type":"note","confidence":0.8}`}))
		if err != nil {
			t.Fatalf("reported %v, want a usable reply", err)
		}
		if out.Metadata["metadata_status"] != enrichComplete {
			t.Errorf("metadata_status = %v, want complete", out.Metadata["metadata_status"])
		}
	})
}

// A list the model wrote one item per line, or with a trailing newline,
// or after a reasoning block and a blank line, is a list of tags.
func TestReplyStrict_TaggerReadsListsWithNewlines(t *testing.T) {
	cases := []struct{ reply, want string }{
		{"<think>a, b</think>\n\nsqlite, field work", "sqlite|field work"},
		{"sqlite, field work\n", "sqlite|field work"},
		{"sqlite\nfield work\nwildlife", "sqlite|field work|wildlife"},
		{"sqlite,\nfield work,\nwildlife\n", "sqlite|field work|wildlife"},
		{"Tags: sqlite, field work", "sqlite|field work"},
		{"tags:\nsqlite\nfield work", "sqlite|field work"},
		{"sqlite, na, no, field work", "sqlite|na|no|field work"},
	}
	for _, c := range cases {
		t.Run(c.reply, func(t *testing.T) {
			out, err := runRecorded(t, NewTaggerWithLLM(replyLLM{c.reply}))
			if err != nil {
				t.Fatalf("reported %v, want a usable reply", err)
			}
			if got := strings.Join(llmTags(out), "|"); got != c.want {
				t.Errorf("tags = %q, want %q", got, c.want)
			}
		})
	}
}

// A list written as bullets or numbered items is a list of tags without
// its markers; a hyphen or plus that is part of a tag stays.
func TestReplyStrict_TaggerStripsListMarkers(t *testing.T) {
	cases := []struct{ name, reply, want string }{
		{"dash bullets", "- sqlite\n- field work", "sqlite|field work"},
		{"other bullets", "* sqlite\n• wildlife\n+ c++", "sqlite|wildlife|c++"},
		{"numbered", "1. sqlite\n2) field work\n10. wildlife", "sqlite|field work|wildlife"},
		{"mixed", "Tags:\n- sqlite, field-work\n2. c++\n• wildlife", "sqlite|field-work|c++|wildlife"},
		{"hyphenated tags kept", "field-work, c++, -x, 1.5", "field-work|c++|-x|1.5"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := runRecorded(t, NewTaggerWithLLM(replyLLM{c.reply}))
			if err != nil {
				t.Fatalf("reported %v, want a usable reply", err)
			}
			if got := strings.Join(llmTags(out), "|"); got != c.want {
				t.Errorf("tags = %q, want %q", got, c.want)
			}
		})
	}
}

// A reply that says in words there is no tag is no tag, and a valid
// answer: not reported.
func TestReplyStrict_TaggerNoTagsSentenceIsNoAnswer(t *testing.T) {
	for _, reply := range []string{"No tags found.", "no tags", "Tags: none", "None found.", "na", "No", "No relevant tags."} {
		t.Run(reply, func(t *testing.T) {
			out, err := runRecorded(t, NewTaggerWithLLM(replyLLM{reply}))
			if err != nil {
				t.Errorf("reported %v, want a valid empty answer", err)
			}
			if got := llmTags(out); len(got) != 0 {
				t.Errorf("tags = %v, want none", got)
			}
		})
	}
}

func mentionStrings(o *storage.KnowledgeObject) []string {
	var out []string
	for _, u := range o.Mentions {
		out = append(out, u.String())
	}
	return out
}

// The entity list is read after the reasoning block, and only whole
// @namespace.slug tokens are mentions.
func TestReplyStrict_EntityExtractorReadsOnlyTheAnswer(t *testing.T) {
	cases := []struct{ reply, want string }{
		{"<think>it names Bo, so @person.bo</think>@person.bo", "ctxt://entity/person/bo"},
		{"<think>maybe @org.acme</think>", ""},
		{"@person.bo, so @org.acme", "ctxt://entity/person/bo"},
		{"@person.bo\n@org.acme", "ctxt://entity/person/bo|ctxt://entity/org/acme"},
		{"@person.bo, \n\n@org.acme\n", "ctxt://entity/person/bo|ctxt://entity/org/acme"},
		{"person.bo, @Bad.Case, @x", "ctxt://entity/person/bo"},
	}
	for _, c := range cases {
		t.Run(c.reply, func(t *testing.T) {
			out, err := runRecorded(t, NewEntityExtractorWithLLM(replyLLM{c.reply}))
			if err != nil {
				t.Fatalf("reported %v", err)
			}
			if got := strings.Join(mentionStrings(out), "|"); got != c.want {
				t.Errorf("mentions = %q, want %q", got, c.want)
			}
		})
	}
}
