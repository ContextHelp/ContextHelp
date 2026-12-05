package steps

import (
	"context"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type Sectioner struct {
	pipeline.BaseContract
	llm providers.LLMProvider
}

func NewSectioner() *Sectioner {
	return &Sectioner{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{"RawContent"},
			Produces:  []string{"Sections", "Graph"},
			Resources: []string{pipeline.ResourceLLM},
			// 2: a section summary drops reasoning text and answers such
			// as "None."; none is stored then.
			// 3: a section summary is written in the document's language.
			Version: 3,
		}),
	}
}

// NewSectionerWithLLM creates a Sectioner that uses an LLM to generate section summaries.
func NewSectionerWithLLM(llm providers.LLMProvider) *Sectioner {
	s := NewSectioner()
	s.llm = llm
	return s
}

func (s *Sectioner) Name() string { return "sectioner" }

func (s *Sectioner) ProviderUses(context.Context) []pipeline.ProviderUse { return llmUses(s.llm) }

func (s *Sectioner) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	// A draft whose media steps emitted content representation nodes (any
	// kind but summary) is already sectioned: the nodes are the text. Splitting RawContent again would
	// index it a second time and reuse node ordinals.
	if representation.HasContent(draft.Graph) {
		return draft, nil
	}
	if isNoTranscriptDraft(draft) {
		return draft, nil
	}

	content := draft.RawContent

	// Split on markdown headings (## ...).
	lines := strings.Split(content, "\n")
	var sections []storage.Section
	var currentTitle string
	var currentContent strings.Builder
	order := 0

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") {
			// Flush previous section.
			if currentContent.Len() > 0 || currentTitle != "" {
				sections = append(sections, storage.Section{
					Title:   currentTitle,
					Content: strings.TrimSpace(currentContent.String()),
					Order:   order,
				})
				order++
			}
			currentTitle = strings.TrimPrefix(trimmed, "## ")
			currentContent.Reset()
		} else {
			currentContent.WriteString(line)
			currentContent.WriteString("\n")
		}
	}

	// Flush last section.
	if currentContent.Len() > 0 || currentTitle != "" {
		sections = append(sections, storage.Section{
			Title:   currentTitle,
			Content: strings.TrimSpace(currentContent.String()),
			Order:   order,
		})
	}

	// If no headings found, treat entire content as one section.
	if len(sections) == 0 {
		sections = []storage.Section{{
			Title:   "",
			Content: strings.TrimSpace(content),
			Order:   0,
		}}
	}

	// If an LLM is available and the content is substantial, generate a summary
	// for each section that lacks one.
	if canGenerate(s.llm) && len(draft.RawContent) >= 200 {
		s.summarize(ctx, sections, doclang.Instruction(doclang.Detect(draft.RawContent), "summary"))
	}

	draft.Sections = sections

	// Emit canonical graph nodes: root summary + one section node per section.
	// Skip if ID is empty (e.g., in-pipeline drafts before ID assignment).
	if draft.ID == "" {
		return draft, nil
	}
	if draft.Graph == nil {
		draft.Graph = &storage.ObjectGraph{}
	}
	rootID := ensureRoot(draft, "root", draft.RawContent)
	for i, sec := range sections {
		secID := freeNodeID(draft.Graph, draft.ID, storage.NodeTypeSection, i)
		draft.Graph.Nodes = append(draft.Graph.Nodes, storage.GraphNode{
			ID:       secID,
			NodeType: storage.NodeTypeSection,
			Label:    sec.Title,
			Content:  sec.Content,
			Order:    i,
			Metadata: sec.Metadata,
		})
		draft.Graph.Edges = append(draft.Graph.Edges, storage.GraphEdge{
			ID:       fmt.Sprintf("%s->%s", rootID, secID),
			FromID:   rootID,
			ToID:     secID,
			EdgeType: storage.EdgeTypeContains,
		})
	}

	return draft, nil
}

// summarize asks the LLM for a one-sentence summary of each section long
// enough to have one. A reply of only reasoning, or one that says there is
// nothing ("None."), stores no summary.
func (s *Sectioner) summarize(ctx context.Context, sections []storage.Section, instruction string) {
	for i, sec := range sections {
		body := sec.Content
		if len(body) < 50 {
			continue
		}
		if len(body) > 1000 {
			body = body[:1000]
		}
		prompt := "Write a one-sentence summary of the following text. Return only the summary, no explanation."
		if instruction != "" {
			prompt += " " + instruction
		}
		prompt += "\n\nText:\n" + body
		reply, err := s.llm.Generate(ctx, prompt)
		if err != nil {
			continue // on failure, leave Summary empty and continue
		}
		summary := strings.TrimSpace(stripThink(reply))
		if summary == "" {
			providers.ReportUnusableReply(ctx, "sectioner", "empty summary")
		}
		if isNoAnswer(summary) {
			continue
		}
		if sections[i].Metadata == nil {
			sections[i].Metadata = make(map[string]any)
		}
		sections[i].Metadata["summary"] = summary
	}
}
