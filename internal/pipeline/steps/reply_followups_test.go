package steps

import (
	"context"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func runRecorded(t *testing.T, step pipeline.PipelineStep) (*storage.KnowledgeObject, error) {
	t.Helper()
	ctx, rec := providers.WithCallRecorder(context.Background())
	out, err := step.Run(ctx, unusableDraft())
	if err != nil {
		t.Fatal(err)
	}
	return out, rec.Err()
}

// A reasoning model's think block may hold braces; the reply that follows
// it is the answer.
func TestReplyFollowups_ThinkBlockIsNotTheAnswer(t *testing.T) {
	const think = "<think>The shape is {\"a\": 1}, so I will answer {carefully}.</think>\n"
	t.Run("graph_extractor", func(t *testing.T) {
		out, err := runRecorded(t, NewGraphExtractorWithLLM(replyLLM{think + `{"summary":"Ledger in SQLite","topics":["ledger"]}`}))
		if err != nil {
			t.Fatalf("reported %v, want a usable reply", err)
		}
		var summary bool
		for _, n := range out.Graph.Nodes {
			summary = summary || (n.NodeType == storage.NodeTypeSummary && n.Label == "Ledger in SQLite")
		}
		if !summary {
			t.Errorf("no summary node from the answer: %+v", out.Graph.Nodes)
		}
	})
	t.Run("structured_metadata", func(t *testing.T) {
		out, err := runRecorded(t, NewStructuredMetadataExtractorWithLLM(replyLLM{think + `{"type":"decision","topics":["ledger"],"source_type":"note","confidence":0.8}`}))
		if err != nil {
			t.Fatalf("reported %v, want a usable reply", err)
		}
		if out.Metadata["metadata_status"] != enrichComplete {
			t.Errorf("metadata_status = %v, want complete", out.Metadata["metadata_status"])
		}
	})
	t.Run("only a think block is unusable", func(t *testing.T) {
		for name, step := range map[string]pipeline.PipelineStep{
			"graph_extractor":     NewGraphExtractorWithLLM(replyLLM{think}),
			"structured_metadata": NewStructuredMetadataExtractorWithLLM(replyLLM{think + "<think>unclosed {"}),
			"tagger":              NewTaggerWithLLM(replyLLM{think}),
			"sectioner":           NewSectionerWithLLM(replyLLM{think}),
		} {
			if _, err := runRecorded(t, step); err == nil {
				t.Errorf("%s: a reply of only reasoning was not reported", name)
			}
		}
	})
}

func llmTags(o *storage.KnowledgeObject) []string {
	var out []string
	for _, tag := range o.Tags {
		if tag.Source == "llm" {
			out = append(out, tag.Label)
		}
	}
	return out
}

// A reply that answers "nothing" in words is no tag.
func TestReplyFollowups_TaggerDropsJunk(t *testing.T) {
	for _, reply := range []string{"none", "None.", "N/A", "n/a", "[]", "null", "-",
		"I could not find any tags that would fit this content, sorry.",
		"<think>maybe: a, b</think>none"} {
		out, _ := runRecorded(t, NewTaggerWithLLM(replyLLM{reply}))
		if got := llmTags(out); len(got) != 0 {
			t.Errorf("reply %q made tags %v", reply, got)
		}
	}
	out, err := runRecorded(t, NewTaggerWithLLM(replyLLM{"<think>a, b</think>sqlite, field work, None"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(llmTags(out), "|"); got != "sqlite|field work" {
		t.Errorf("tags = %q, want the real ones only", got)
	}
}

func TestReplyFollowups_SectionerDropsJunkSummary(t *testing.T) {
	summary := func(o *storage.KnowledgeObject) any {
		if len(o.Sections) == 0 || o.Sections[0].Metadata == nil {
			return nil
		}
		return o.Sections[0].Metadata["summary"]
	}
	for _, reply := range []string{"None.", "N/A", "none", "[]", "<think>why</think>", "<think>why</think>None"} {
		out, _ := runRecorded(t, NewSectionerWithLLM(replyLLM{reply}))
		if got := summary(out); got != nil {
			t.Errorf("reply %q stored summary %q", reply, got)
		}
	}
	out, err := runRecorded(t, NewSectionerWithLLM(replyLLM{"<think>hmm</think>\nRangers keep a ledger.\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := summary(out); got != "Rangers keep a ledger." {
		t.Errorf("summary = %v", got)
	}
}
