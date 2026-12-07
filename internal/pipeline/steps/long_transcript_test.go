package steps

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	longEarlyEnSentence = "The government announced that the visit to Ecole Polytechnique will take place for the teams that need these agreements, as part of the engineering program that we prepared together."
	longLateFrSentence  = "Le gouvernement a annoncé que la visite à l'École Polytechnique aura lieu pour les équipes qui ont besoin de ces accords, dans le cadre du projet que nous avons préparé ensemble."
	longLateEntityLine  = "During the closing session, Helios Foundry confirmed that its propulsion engineers completed the validation milestones ahead of schedule."
	longLateClaimQuote  = "Helios Foundry delivered the final orbital relay module in 2026 after forty months of testing."
)

// buildLongTranscriptFixture builds a ~150,000-rune English transcript with:
//   - "Ecole Polytechnique" in an English passage near the beginning,
//   - "Helios Foundry", a French passage mentioning "École Polytechnique", and
//     longLateClaimQuote placed strictly past rune offset 105,000.
func buildLongTranscriptFixture(t *testing.T) (text string, lateEntityOffset int, lateClaimOffset int) {
	t.Helper()
	var b strings.Builder
	b.WriteString(longEarlyEnSentence)
	b.WriteString("\n\n")

	// Fill past rune offset 105,000 with distinct English paragraphs.
	for i := 0; utf8.RuneCountInString(b.String()) < 106_000; i++ {
		fmt.Fprintf(&b, "Transcript block %04d reviews quarterly engineering coordination notes and infrastructure diagnostics across regional workstations without naming external organizations.\n", i)
	}

	lateEntityOffset = utf8.RuneCountInString(b.String())
	b.WriteString("\n")
	b.WriteString(longLateEntityLine)
	b.WriteString("\n\n")
	b.WriteString(longLateFrSentence)
	b.WriteString("\n\n")

	lateClaimOffset = utf8.RuneCountInString(b.String())
	b.WriteString(longLateClaimQuote)
	b.WriteString("\n\n")

	// Pad to ~150,000 runes total.
	for i := 0; utf8.RuneCountInString(b.String()) < 150_000; i++ {
		fmt.Fprintf(&b, "Closing transcript block %04d records routine audio checks and archiving details for the workshop archive.\n", i)
	}

	text = b.String()
	if got := utf8.RuneCountInString(text); got < 150_000 {
		t.Fatalf("fixture runes = %d, want >= 150000", got)
	}
	if lateEntityOffset <= 105_000 || lateClaimOffset <= 105_000 {
		t.Fatalf("late offsets = (%d, %d), want both > 105000", lateEntityOffset, lateClaimOffset)
	}
	return text, lateEntityOffset, lateClaimOffset
}

type windowCaptureLLM struct {
	mu      sync.Mutex
	prompts []string
	fn      func(content string) string
}

func (l *windowCaptureLLM) Name() string { return "window-capture-fake" }

func (l *windowCaptureLLM) Generate(_ context.Context, prompt string) (string, error) {
	l.mu.Lock()
	l.prompts = append(l.prompts, prompt)
	l.mu.Unlock()
	_, content, _ := strings.Cut(prompt, "Content:\n")
	return l.fn(content), nil
}

func (l *windowCaptureLLM) callCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.prompts)
}

func multiWindowEntityReply(content string) string {
	var items []rawEntityItem
	if strings.Contains(content, "Ecole Polytechnique") {
		items = append(items, rawEntityItem{NS: "org", Name: "Ecole Polytechnique", Type: "university"})
	}
	if strings.Contains(content, "École Polytechnique") {
		items = append(items, rawEntityItem{NS: "org", Name: "École Polytechnique", Type: "university"})
	}
	if strings.Contains(content, "Helios Foundry") {
		items = append(items, rawEntityItem{NS: "org", Name: "Helios Foundry", Type: "company"})
	}
	if len(items) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(items)
	return string(b)
}

type recordingEntityStore struct {
	*stubEntityStore
	recordedLabels []storage.EntityLabel
}

func (r *recordingEntityStore) AddLabels(_ context.Context, labels []storage.EntityLabel) (int, error) {
	r.recordedLabels = append(r.recordedLabels, labels...)
	return len(labels), nil
}

func TestEntityExtractor_MultiWindow150kExtractsLateEntityAndMergesLabels(t *testing.T) {
	doc, _, _ := buildLongTranscriptFixture(t)
	llm := &windowCaptureLLM{fn: multiWindowEntityReply}

	extractor := NewEntityExtractorWithOpts(llm, WithEntityMaxWindows(DefaultEntityMaxWindows))
	draft := &storage.KnowledgeObject{
		ID:         "obj-long-150k",
		RawContent: doc,
		Metadata:   map[string]any{MetaDocLanguage: "en"},
	}

	got, err := extractor.Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("entity_extractor run: %v", err)
	}

	if calls := llm.callCount(); calls <= 1 || calls > DefaultEntityMaxWindows {
		t.Fatalf("LLM calls = %d, want between 2 and %d", calls, DefaultEntityMaxWindows)
	}

	gotMentions := make([]string, len(got.Mentions))
	for i, u := range got.Mentions {
		gotMentions[i] = u.String()
	}
	const (
		ecoleURI  = "ctxt://entity/org/ecole-polytechnique"
		heliosURI = "ctxt://entity/org/helios-foundry"
	)
	if len(gotMentions) != 2 {
		t.Fatalf("mentions = %v, want 2 deduplicated mentions (%s and %s)", gotMentions, ecoleURI, heliosURI)
	}
	if !slices.Contains(gotMentions, ecoleURI) || !slices.Contains(gotMentions, heliosURI) {
		t.Fatalf("mentions = %v, want %s and %s", gotMentions, ecoleURI, heliosURI)
	}

	// Primary label on the entity_mention node preserves the first-seen English form.
	mn := got.Graph.MentionNode(ecoleURI)
	if mn == nil {
		t.Fatalf("missing entity_mention node for %s", ecoleURI)
	}
	if mn.Metadata[MetaEntityLabel] != "Ecole Polytechnique" || mn.Metadata[MetaEntityLabelLang] != "en" {
		t.Errorf("primary label = (%v, %v), want (Ecole Polytechnique, en)",
			mn.Metadata[MetaEntityLabel], mn.Metadata[MetaEntityLabelLang])
	}

	// EntityResolver records all distinct (slug, label, lang) labels across windows.
	recEntities := &recordingEntityStore{stubEntityStore: newStubEntityStore()}
	resolver := NewEntityResolverWithStores(recEntities, &stubEdgeStore{})
	if _, err := resolver.Run(context.Background(), got); err != nil {
		t.Fatalf("entity_resolver run: %v", err)
	}

	wantLabels := map[string]bool{
		"org/ecole-polytechnique|en|Ecole Polytechnique": true,
		"org/ecole-polytechnique|fr|École Polytechnique": true,
		"org/helios-foundry|en|Helios Foundry":           true,
	}
	for _, l := range recEntities.recordedLabels {
		delete(wantLabels, l.EntitySlug+"|"+l.Lang+"|"+l.Label)
	}
	if len(wantLabels) != 0 {
		t.Errorf("entity_resolver missed labels %v; recorded = %+v", wantLabels, recEntities.recordedLabels)
	}
}

func TestEntityExtractor_SingleWindowPreservesHeadTruncation(t *testing.T) {
	doc, _, _ := buildLongTranscriptFixture(t)
	var seenContent string
	llm := &windowCaptureLLM{fn: func(content string) string {
		seenContent = content
		return multiWindowEntityReply(content)
	}}

	// NewEntityExtractorWithLLM defaults to 1 window of 2000 runes.
	draft := &storage.KnowledgeObject{ID: "obj-short-compat", RawContent: doc}
	got, err := NewEntityExtractorWithLLM(llm).Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if calls := llm.callCount(); calls != 1 {
		t.Fatalf("LLM calls = %d, want 1", calls)
	}
	if n := utf8.RuneCountInString(seenContent); n > singleWindowEntityChars {
		t.Errorf("single-window content runes = %d, want <= %d", n, singleWindowEntityChars)
	}
	for _, u := range got.Mentions {
		if u.String() == "ctxt://entity/org/helios-foundry" {
			t.Errorf("single-window extractor should not reach late entity past offset 105k")
		}
	}
}

func TestEntityExtractor_StridesBeyondMaxWindowBudget(t *testing.T) {
	// Construct a 260,000-rune document that exceeds maxWindows * windowChars (6 * 10,000 = 60,000).
	var b strings.Builder
	b.WriteString("Head section introduces Northwind Labs in detail for the engineering review.\n\n")
	for utf8.RuneCountInString(b.String()) < 252_000 {
		b.WriteString("Filler sentence describing routine measurements and operational status updates for the long recording session.\n")
	}
	b.WriteString("\nTail section introduces Solstice Dynamics as the final partner on the project.\n")
	doc := b.String()

	llm := &windowCaptureLLM{fn: func(content string) string {
		var items []rawEntityItem
		if strings.Contains(content, "Northwind Labs") {
			items = append(items, rawEntityItem{NS: "org", Name: "Northwind Labs", Type: "company"})
		}
		if strings.Contains(content, "Solstice Dynamics") {
			items = append(items, rawEntityItem{NS: "org", Name: "Solstice Dynamics", Type: "company"})
		}
		if len(items) == 0 {
			return "[]"
		}
		raw, _ := json.Marshal(items)
		return string(raw)
	}}

	ex := NewEntityExtractorWithOpts(llm, WithEntityMaxWindows(6), WithEntityWindowChars(10_000))
	got, err := ex.Run(context.Background(), &storage.KnowledgeObject{ID: "obj-stride", RawContent: doc})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if calls := llm.callCount(); calls != 6 {
		t.Fatalf("strided LLM calls = %d, want 6", calls)
	}
	gotURIs := make([]string, len(got.Mentions))
	for i, u := range got.Mentions {
		gotURIs[i] = u.String()
	}
	if !slices.Contains(gotURIs, "ctxt://entity/org/northwind-labs") || !slices.Contains(gotURIs, "ctxt://entity/org/solstice-dynamics") {
		t.Errorf("strided mentions = %v, want both head (northwind-labs) and tail (solstice-dynamics)", gotURIs)
	}
}

func TestEntityWindows_NeverSplitsUTF8Runes(t *testing.T) {
	doc := strings.Repeat("é", 40_000)
	for _, ws := range [][]string{
		entityWindows(doc, 1, 0),
		entityWindows(doc, 4, 14_000),
		entityWindows(doc, 2, 10_000),
	} {
		if len(ws) == 0 {
			t.Fatal("expected non-empty windows")
		}
		for i, w := range ws {
			if !utf8.ValidString(w) {
				t.Fatalf("window %d is not valid UTF-8", i)
			}
		}
	}

	// Verify ClaimExtractor links claims using alt labels as well.
	now := time.Now().UTC()
	draft := &storage.KnowledgeObject{
		ID:         "obj-alt-claim",
		RawContent: longLateFrSentence,
		CreatedAt:  now,
		Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{{
			ID:       "obj-alt-claim/entity_mention/0",
			NodeType: storage.NodeTypeEntityMention,
			Label:    "ctxt://entity/org/ecole-polytechnique",
			Metadata: map[string]any{
				MetaEntityLabel:     "Ecole Polytechnique",
				MetaEntityLabelLang: "en",
				MetaEntityAltLabels: []map[string]any{
					{"label": "École Polytechnique", "lang": "fr"},
				},
			},
		}}},
	}
	claimLLMStub, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(claimItem{
			Proposition: "La visite à l'École Polytechnique est annoncée.",
			Quote:       longLateFrSentence,
			Kind:        "event",
			Entities:    []string{"École Polytechnique"},
		}), nil
	})
	out, err := NewClaimExtractorWithLLM(claimLLMStub).Run(context.Background(), draft)
	if err != nil {
		t.Fatalf("claim_extractor run: %v", err)
	}
	cs := out.Claims()
	if len(cs) != 1 || !slices.Contains(cs[0].Entities, "org/ecole-polytechnique") {
		t.Errorf("claims = %+v, want link to org/ecole-polytechnique via alt label", cs)
	}
}
