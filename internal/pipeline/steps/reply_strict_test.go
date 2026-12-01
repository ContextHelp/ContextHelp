package steps

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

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

// A JSON reply after a leftover "</think>" parses, and so does one whose
// value holds a literal "</think>", which stays in the value.
func TestReplyStrict_LeftoverThinkCloseInJSON(t *testing.T) {
	summaryOf := func(o *storage.KnowledgeObject) []string {
		var out []string
		for _, n := range o.Graph.Nodes {
			if n.NodeType == storage.NodeTypeSummary {
				out = append(out, n.Label)
			}
		}
		return out
	}
	for _, c := range []struct{ name, reply, summary string }{
		{"close before the object", `reasoning</think>{"summary":"ledger notes","topics":["ledger"]}`, "ledger notes"},
		{"close inside a value", `{"summary":"closing </think> tags","topics":["ledger"]}`, "closing </think> tags"},
	} {
		t.Run("graph_extractor/"+c.name, func(t *testing.T) {
			out, err := runRecorded(t, NewGraphExtractorWithLLM(replyLLM{c.reply}))
			if err != nil {
				t.Fatalf("reported %v, want a usable reply", err)
			}
			if got := summaryOf(out); len(got) != 1 || got[0] != c.summary {
				t.Errorf("summary nodes = %q, want %q", got, c.summary)
			}
		})
	}
	for _, c := range []struct{ name, reply, topic string }{
		{"close before the object", `reasoning</think>{"type":"decision","topics":["ledger"],"source_type":"note","confidence":0.8}`, "ledger"},
		{"close inside a value", `{"type":"decision","topics":["closing </think> tags"],"source_type":"note","confidence":0.8}`, "closing </think> tags"},
	} {
		t.Run("structured_metadata/"+c.name, func(t *testing.T) {
			out, err := runRecorded(t, NewStructuredMetadataExtractorWithLLM(replyLLM{c.reply}))
			if err != nil {
				t.Fatalf("reported %v, want a usable reply", err)
			}
			if out.Metadata["metadata_status"] != enrichComplete {
				t.Errorf("metadata_status = %v, want complete", out.Metadata["metadata_status"])
			}
			if got := fmt.Sprintf("%+v", out.Metadata["enrichment.structured_metadata"]); !strings.Contains(got, c.topic) {
				t.Errorf("metadata = %s, want topic %q", got, c.topic)
			}
		})
	}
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
