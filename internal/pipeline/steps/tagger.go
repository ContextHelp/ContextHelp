package steps

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

var stopWords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "but": true,
	"in": true, "on": true, "at": true, "to": true, "for": true, "of": true,
	"with": true, "by": true, "from": true, "is": true, "are": true, "was": true,
	"were": true, "be": true, "been": true, "being": true, "have": true, "has": true,
	"had": true, "do": true, "does": true, "did": true, "will": true, "would": true,
	"could": true, "should": true, "may": true, "might": true, "shall": true,
	"can": true, "need": true, "must": true, "it": true, "its": true, "this": true,
	"that": true, "these": true, "those": true, "i": true, "you": true, "he": true,
	"she": true, "we": true, "they": true, "me": true, "him": true, "her": true,
	"us": true, "them": true, "my": true, "your": true, "his": true, "our": true,
	"their": true, "what": true, "which": true, "who": true, "whom": true,
	"not": true, "no": true, "if": true, "then": true, "so": true, "as": true,
}

type Tagger struct {
	pipeline.BaseContract
	maxTags int
	llm     providers.LLMProvider
}

func NewTagger() *Tagger {
	return &Tagger{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{"RawContent"},
			Produces:  []string{"Tags", "Graph"},
			Resources: []string{pipeline.ResourceLLM},
			// 2: model tags drop reasoning text and answers such as
			// "none", "N/A" or "[]", and a reply of sentences makes none.
			// 3: model tags are written in the content's language.
			Version: 3,
		}),
		maxTags: 10,
	}
}

// NewTaggerWithLLM creates a Tagger that uses an LLM to augment heuristic tagging.
func NewTaggerWithLLM(llm providers.LLMProvider) *Tagger {
	t := NewTagger()
	t.llm = llm
	return t
}

func (t *Tagger) Name() string { return "tagger" }

func (t *Tagger) ProviderUses(context.Context) []pipeline.ProviderUse { return llmUses(t.llm) }

// Run extracts heuristic + (optional) LLM tags from draft.RawContent and
// merges them with any pre-existing draft.Tags entries that have
// every source it does not own: user, github, and tags added by earlier
// steps (installed steps via add_tags, other built-ins). The tagger owns
// only Source "auto" and "llm": those are dropped and regenerated, so a
// re-run never duplicates them. Pre-existing tags WIN on lowercase-label
// collision, operator intent first.
func (t *Tagger) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	// preserve any caller-asserted user tags pre-populated on the
	// draft (by jobs.worker via Job.UserHints, or by Service.Analyze on
	// the raw path). They will be merged in below the auto-extracted set.
	var userTags []storage.Tag
	for _, tag := range draft.Tags {
		if tag.Source != "auto" && tag.Source != "llm" {
			userTags = append(userTags, tag)
		}
	}

	words := tokenize(draft.RawContent)
	if len(words) == 0 {
		draft.Tags = userTags
		return draft, nil
	}

	freq := make(map[string]int)
	for _, w := range words {
		if !stopWords[w] && len(w) > 2 {
			freq[w]++
		}
	}

	type wordCount struct {
		word  string
		count int
	}
	counts := make([]wordCount, 0, len(freq))
	for w, c := range freq {
		counts = append(counts, wordCount{w, c})
	}
	sort.Slice(counts, func(i, j int) bool {
		if counts[i].count != counts[j].count {
			return counts[i].count > counts[j].count
		}
		return counts[i].word < counts[j].word
	})

	limit := t.maxTags
	if len(counts) < limit {
		limit = len(counts)
	}

	maxCount := 1
	if len(counts) > 0 {
		maxCount = counts[0].count
	}

	tags := make([]storage.Tag, limit)
	for i := 0; i < limit; i++ {
		tags[i] = storage.Tag{
			Label:  counts[i].word,
			Weight: float64(counts[i].count) / float64(maxCount),
			Source: "auto",
		}
	}

	// If an LLM is available and content is substantial, augment with LLM-derived tags.
	if canGenerate(t.llm) && len(draft.RawContent) >= 100 {
		tags = t.addLLMTags(ctx, draft.RawContent, tags)
	}

	// merge user-asserted tags with auto-extracted ones, dedup by
	// lowercase label. User tags win on collision — they come first in the
	// final slice and the auto/llm entry is dropped.
	merged := mergeUserTags(userTags, tags)
	draft.Tags = merged

	// Emit canonical graph nodes: one NodeTypeTag node per tag.
	// Skip if ID is empty (in-pipeline drafts before ID assignment).
	if draft.ID != "" {
		if draft.Graph == nil {
			draft.Graph = &storage.ObjectGraph{}
		}
		pre := slices.Clone(draft.Graph.Nodes)
		for i, tag := range merged {
			if ownNode(pre, storage.NodeTypeTag, tag.Label, "tagger") {
				continue
			}
			tagID := freeNodeID(draft.Graph, draft.ID, storage.NodeTypeTag, i)
			draft.Graph.Nodes = append(draft.Graph.Nodes, storage.GraphNode{
				ID:       tagID,
				NodeType: storage.NodeTypeTag,
				Label:    tag.Label,
				Order:    i,
				Metadata: map[string]any{
					"weight": tag.Weight,
					"source": tag.Source,
				},
			})
		}
	}

	return draft, nil
}

// mergeUserTags combines caller-asserted user tags (Source:"user") with
// auto-extracted tags, with user tags WINNING on lowercase-label collision.
// User tags appear first in the result so downstream consumers
// that read positionally see operator intent at the top.
func mergeUserTags(userTags, autoTags []storage.Tag) []storage.Tag {
	if len(userTags) == 0 {
		return autoTags
	}
	seen := make(map[string]struct{}, len(userTags)+len(autoTags))
	out := make([]storage.Tag, 0, len(userTags)+len(autoTags))
	for _, t := range userTags {
		key := taglabel.Key(t.Label)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
	}
	for _, t := range autoTags {
		key := taglabel.Key(t.Label)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
	}
	return out
}

// addLLMTags appends the LLM's tags for raw that tags does not already
// hold, each at weight 0.5. On an LLM failure tags comes back unchanged.
func (t *Tagger) addLLMTags(ctx context.Context, raw string, tags []storage.Tag) []storage.Tag {
	content := raw
	if len(content) > 1000 {
		content = content[:1000]
	}
	prompt := "Extract 3-7 concise tags for this content. Return only a comma-separated list, no explanation."
	if instruction := doclang.Instruction(doclang.Detect(content), "tags"); instruction != "" {
		prompt += " " + instruction
	}
	prompt += "\n\nContent:\n" + content
	if resp, err := t.llm.Generate(ctx, prompt); err == nil {
		existing := make(map[string]bool)
		for _, tag := range tags {
			existing[taglabel.Key(tag.Label)] = true
		}
		resp = strings.TrimSpace(providers.StripThink(resp))
		if resp == "" {
			providers.ReportUnusableReply(ctx, "tagger", "empty tag list")
		}
		resp = strings.TrimSpace(tagsLabel.ReplaceAllString(resp, ""))
		if isNoAnswer(resp) {
			// "none", "No tags found.": a valid answer with no tag.
			return tags
		}
		// Items are comma-separated, one per line, or both.
		parts := strings.FieldsFunc(resp, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })
		for i, part := range parts {
			parts[i] = listMarker.ReplaceAllString(strings.TrimSpace(part), "")
			if isProse(parts[i]) {
				// A sentence in place of a list: none of the reply is a tag.
				providers.ReportUnusableReply(ctx, "tagger", "not a tag list")
				return tags
			}
		}
		for _, part := range parts {
			label := strings.ToLower(part)
			if isNoAnswerItem(label) {
				continue
			}
			if !existing[taglabel.Key(part)] {
				tags = append(tags, storage.Tag{
					Label:  label,
					Weight: 0.5,
					Source: "llm",
				})
				existing[taglabel.Key(part)] = true
			}
		}
	}
	// On LLM failure, silently fall back to heuristic tags already computed.
	return tags
}

func tokenize(text string) []string {
	f := func(c rune) bool {
		return !unicode.IsLetter(c) && !unicode.IsDigit(c)
	}
	fields := strings.FieldsFunc(text, f)
	words := make([]string, 0, len(fields))
	for _, w := range fields {
		words = append(words, strings.ToLower(w))
	}
	return words
}

// maxTagWords is the longest label taken as a tag: a longer piece of a
// reply is a sentence the model wrote instead of a list.
const maxTagWords = 4

// tagsLabel is a "Tags:" heading a model may put before its list.
var tagsLabel = regexp.MustCompile(`(?i)^tags\s*:`)

// listMarker is the bullet ("-", "*", "•", "+") or number ("1.", "1)")
// a model may put before an item of its list, with the space after it: a
// hyphen or plus inside a tag ("field-work", "c++", "-x") is not one.
var listMarker = regexp.MustCompile(`^(?:[-*•+]|\d+[.)])\s+`)

// isProse reports whether label, one trimmed item of a reply, is a
// sentence rather than a tag.
func isProse(label string) bool {
	return len(strings.Fields(label)) > maxTagWords
}
