package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// graphExtractorPrompt is the system prompt sent to the LLM.
// The LLM must return a single JSON object with the schema below.
const graphExtractorPrompt = `You are a knowledge extraction assistant. Given content, extract the following
in a single JSON response with these fields:
- summary: string — one-sentence summary of the content (required, non-empty)
- topics: []string — relevant topic/tag labels (0–10 items)
- decisions: []string — explicit decisions stated in the content (0–10 items)
- open_questions: []string — open questions raised but not answered (0–10 items)
- artifacts: []string — referenced artifacts, files, tools, or products (0–10 items)

Return ONLY valid JSON, keys in English. Example:
{"summary":"...","topics":["go","testing"],"decisions":["Use SQLite"],"open_questions":["Which auth?"],"artifacts":["go.mod","Makefile"]}

%sContent:
`

// graphExtractorPromptFor returns the prompt for content, with the
// instruction to write the free text in the content's language when it is
// detected.
func graphExtractorPromptFor(content string) string {
	instruction := doclang.Instruction(doclang.Detect(content), "summary, topics, decisions and open questions")
	if instruction != "" {
		instruction += "\n\n"
	}
	return fmt.Sprintf(graphExtractorPrompt, instruction)
}

// graphExtractResponse is the expected JSON structure from the LLM.
type graphExtractResponse struct {
	Summary       string   `json:"summary"`
	Topics        []string `json:"topics"`
	Decisions     []string `json:"decisions"`
	OpenQuestions []string `json:"open_questions"`
	Artifacts     []string `json:"artifacts"`
}

// GraphExtractor does a single LLM pass to emit typed graph nodes:
// summary, tags (topics), decisions, open questions, and artifacts.
// All nodes are connected to the KO root via EdgeTypeContains edges.
type GraphExtractor struct {
	pipeline.BaseContract
	llm providers.LLMProvider
}

// NewGraphExtractor creates a GraphExtractor without an LLM (no-op mode).
func NewGraphExtractor() *GraphExtractor {
	return &GraphExtractor{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:     []string{"RawContent"},
			Produces:     []string{"Graph"},
			Resources:    []string{pipeline.ResourceLLM},
			Capabilities: []string{"llm"},
			// 2: a reasoning block ahead of the JSON no longer defeats
			// parsing, so a reply that failed before now yields nodes.
			// 3: summary, topics, decisions and questions are written in the
			// content's language.
			Version: 3,
		}),
	}
}

// NewGraphExtractorWithLLM creates a GraphExtractor that uses the given LLM provider.
func NewGraphExtractorWithLLM(llm providers.LLMProvider) *GraphExtractor {
	g := NewGraphExtractor()
	g.llm = llm
	return g
}

// trimToJSONObject strips what an LLM wraps around a JSON object
// (reasoning blocks, markdown code fences, prose): everything before the first '{' and
// after the last '}'.
func trimToJSONObject(raw string) string {
	cleaned := strings.TrimSpace(providers.StripThinkJSON(raw))
	if idx := strings.Index(cleaned, "{"); idx > 0 {
		cleaned = cleaned[idx:]
	}
	if end := strings.LastIndex(cleaned, "}"); end >= 0 && end < len(cleaned)-1 {
		cleaned = cleaned[:end+1]
	}
	return cleaned
}

// Name returns the step identifier.
func (g *GraphExtractor) Name() string { return "graph_extractor" }

func (g *GraphExtractor) ProviderUses(context.Context) []pipeline.ProviderUse { return llmUses(g.llm) }

// Run performs the single LLM extraction pass and writes nodes/edges into ko.Graph.
// No-ops when: LLM is nil, or RawContent is empty.
func (g *GraphExtractor) Run(ctx context.Context, ko *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if !canGenerate(g.llm) {
		return ko, nil
	}
	content := ko.RawContent
	if strings.TrimSpace(content) == "" {
		return ko, nil
	}
	// Truncate to keep prompt within reasonable bounds.
	if len(content) > 4000 {
		content = content[:4000]
	}

	raw, err := g.llm.Generate(ctx, graphExtractorPromptFor(content)+content)
	if err != nil {
		// Graph extraction is an enrichment pass over an already-valid
		// object. An unavailable or failing LLM must not fail ingestion,
		// so the object flows on without graph annotations.
		return ko, nil //nolint:nilerr // optional enrichment; LLM failure must not fail ingestion
	}

	var resp graphExtractResponse
	if err := json.Unmarshal([]byte(trimToJSONObject(raw)), &resp); err != nil {
		// LLMs do not reliably emit valid JSON; an unparseable response is
		// an expected outcome, not a pipeline fault. Same degradation as
		// an outright generation failure.
		providers.ReportUnusableReply(ctx, "graph_extractor", "not JSON")
		return ko, nil //nolint:nilerr // optional enrichment; unparseable LLM output must not fail ingestion
	}

	if ko.Graph == nil {
		ko.Graph = &storage.ObjectGraph{}
	}

	// Root node ID: use KO ID when set, else a placeholder.
	rootID := ko.ID
	if rootID == "" {
		rootID = "root"
	}

	// ordinals: the step's own running index per type, moved up past any
	// node already holding the ID (storage.FreeOrdinal).
	created := map[string]int{}
	// Order runs across every type the step emits, from the number of nodes
	// steps made before it (stamped): a foreign node does not move it.
	order := 0
	for _, n := range ko.Graph.Nodes {
		if n.ProducedBy() != "" {
			order++
		}
	}

	// Helper to append a node + EdgeTypeContains from root.
	addNode := func(nodeType, label, content string) {
		nodeOrdinal := storage.FreeOrdinal(ko.Graph, rootID, nodeType, created[nodeType])
		created[nodeType] = nodeOrdinal + 1
		nodeID := storage.NewNodeID(rootID, nodeType, nodeOrdinal)
		ko.Graph.Nodes = append(ko.Graph.Nodes, storage.GraphNode{
			ID:       nodeID,
			NodeType: nodeType,
			Label:    label,
			Content:  content,
			Order:    order,
		})
		order++
		ko.Graph.Edges = append(ko.Graph.Edges, storage.GraphEdge{
			ID:       fmt.Sprintf("%s->%s", rootID, nodeID),
			FromID:   rootID,
			ToID:     nodeID,
			EdgeType: storage.EdgeTypeContains,
		})
	}

	// Summary node.
	if resp.Summary != "" {
		addNode(storage.NodeTypeSummary, resp.Summary, resp.Summary)
	}

	// Tag/topic nodes.
	for _, topic := range resp.Topics {
		t := strings.TrimSpace(topic)
		if t == "" {
			continue
		}
		addNode(storage.NodeTypeTag, t, t)
	}

	// Decision nodes.
	for _, dec := range resp.Decisions {
		d := strings.TrimSpace(dec)
		if d == "" {
			continue
		}
		addNode(storage.NodeTypeDecision, d, d)
	}

	// Open-question nodes.
	for _, q := range resp.OpenQuestions {
		oq := strings.TrimSpace(q)
		if oq == "" {
			continue
		}
		addNode(storage.NodeTypeOpenQuestion, oq, oq)
	}

	// Artifact nodes.
	for _, art := range resp.Artifacts {
		a := strings.TrimSpace(art)
		if a == "" {
			continue
		}
		addNode(storage.NodeTypeArtifact, a, a)
	}

	return ko, nil
}
