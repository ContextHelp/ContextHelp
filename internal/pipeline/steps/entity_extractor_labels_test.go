package steps

import (
	"context"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	uri "hop.top/cite/scheme"
)

func mentionsOf(ss ...string) []uri.URI { return mentions.ParseSlice(ss) }

const (
	frLong      = "Le gouvernement a annoncé que la visite aura lieu pour les équipes qui ont besoin de ces accords, dans le cadre du projet que nous avons préparé ensemble."
	frAllemagne = "Le gouvernement a annoncé que la visite en Allemagne aura lieu pour les équipes qui ont besoin de ces accords, dans le cadre du projet que nous avons préparé."
	enGermany   = "The government said that the visit to Germany will take place for the teams that need these agreements, as part of the project that we have prepared."
)

func runLabelled(t *testing.T, reply string, d *storage.KnowledgeObject) *storage.KnowledgeObject {
	t.Helper()
	out, err := NewEntityExtractorWithLLM(replyLLM{reply}).Run(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// labelOfMention reads the surface form and language the extractor put
// on the entity_mention node of a mention.
func labelOfMention(t *testing.T, o *storage.KnowledgeObject, mention string) (label, lang string) {
	t.Helper()
	n := o.Graph.MentionNode(mention)
	if n == nil {
		t.Fatalf("no entity_mention node for %s in %+v", mention, o.Graph)
	}
	label, _ = n.Metadata[MetaEntityLabel].(string)
	lang, _ = n.Metadata[MetaEntityLabelLang].(string)
	return label, lang
}

func TestEntityExtractorV3RecordsSurfaceFormAndPassageLanguage(t *testing.T) {
	cases := []struct {
		name, content, reply, mention, label, lang string
	}{
		{"french passage", frAllemagne, `[{"ns":"concept","name":"Allemagne","type":"country"}]`, "ctxt://entity/concept/allemagne", "Allemagne", "fr"},
		{"english passage", enGermany, `[{"ns":"concept","name":"Germany","type":"country"}]`, "ctxt://entity/concept/germany", "Germany", "en"},
		{"accents folded in the slug, written form kept", frAllemagne + " L'École Polytechnique en parle.", `[{"ns":"org","name":"École Polytechnique"}]`, "ctxt://entity/org/ecole-polytechnique", "École Polytechnique", "fr"},
		{"a person's name is language-neutral", enGermany + " Mohamed Ali spoke.", `[{"ns":"person","name":"Mohamed Ali"}]`, "ctxt://entity/person/mohamed-ali", "Mohamed Ali", "mul"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := runLabelled(t, c.reply, &storage.KnowledgeObject{ID: "o1", RawContent: c.content})
			if len(out.Mentions) != 1 || out.Mentions[0].String() != c.mention {
				t.Fatalf("mentions = %v, want %s", out.Mentions, c.mention)
			}
			if label, lang := labelOfMention(t, out, c.mention); label != c.label || lang != c.lang {
				t.Errorf("label = %q (%s), want %q (%s)", label, lang, c.label, c.lang)
			}
		})
	}
}

func TestEntityExtractorV3PassageTooShortFallsBackToDocumentLanguage(t *testing.T) {
	// "Berlin: la capitale." is too short to detect; the document is French.
	content := frLong + "\n\nBerlin: la capitale."
	out := runLabelled(t, `[{"ns":"concept","name":"Berlin"}]`, &storage.KnowledgeObject{ID: "o1", RawContent: content,
		Metadata: map[string]any{MetaDocLanguage: "de"}})
	if _, lang := labelOfMention(t, out, "ctxt://entity/concept/berlin"); lang != "de" {
		t.Errorf("lang = %q, want the stored document language", lang)
	}
	// No stored language: the step detects the document's.
	out = runLabelled(t, `[{"ns":"concept","name":"Berlin"}]`, &storage.KnowledgeObject{ID: "o1", RawContent: content})
	if _, lang := labelOfMention(t, out, "ctxt://entity/concept/berlin"); lang != "fr" {
		t.Errorf("lang = %q, want fr detected from the document", lang)
	}
	// Nothing to tell at all: und.
	out = runLabelled(t, `[{"ns":"concept","name":"Berlin"}]`, &storage.KnowledgeObject{ID: "o1", RawContent: "Visite. Berlin. Paris. Rome. Madrid. Vienne. Lisbonne. Oslo."})
	if _, lang := labelOfMention(t, out, "ctxt://entity/concept/berlin"); lang != storage.LabelLangUndetermined {
		t.Errorf("lang = %q, want und", lang)
	}
}

func TestEntityExtractorV3ReadsStructuredReplyStrictly(t *testing.T) {
	d := func() *storage.KnowledgeObject { return &storage.KnowledgeObject{ID: "o1", RawContent: enGermany} }
	cases := []struct{ name, reply, want string }{
		{"think block is not the answer", `<think>maybe [{"ns":"org","name":"Acme"}]</think>[{"ns":"org","name":"Orange"}]`, "ctxt://entity/org/orange"},
		{"unknown namespace dropped", `[{"ns":"planet","name":"Mars"},{"ns":"org","name":"Orange"}]`, "ctxt://entity/org/orange"},
		{"namespace is case-folded", `[{"ns":"ORG","name":"Orange"}]`, "ctxt://entity/org/orange"},
		{"a name with a newline is no name", "[{\"ns\":\"org\",\"name\":\"Or\\nange\"}]", ""},
		{"a name of only punctuation is no name", `[{"ns":"org","name":"!!!"}]`, ""},
		{"empty list", `[]`, ""},
		{"duplicate names make one mention", `[{"ns":"org","name":"Orange"},{"ns":"org","name":"orange"}]`, "ctxt://entity/org/orange"},
		{"reply text around the list", "Here you go:\n[{\"ns\":\"org\",\"name\":\"Orange\"}]\nDone.", "ctxt://entity/org/orange"},
		{"a name over the cap is a sentence", `[{"ns":"org","name":"` + strings.Repeat("a ", 100) + `"}]`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := runLabelled(t, c.reply, d())
			if got := strings.Join(mentionStrings(out), "|"); got != c.want {
				t.Errorf("mentions = %q, want %q", got, c.want)
			}
		})
	}
}

func TestEntityExtractorV3KeepsTheTokenListAndLiteralMentions(t *testing.T) {
	// The v2 reply shape still works and records no label: no surface form.
	out := runLabelled(t, "@person.bo, @org.acme", &storage.KnowledgeObject{ID: "o1", RawContent: enGermany + " See @project.alpha."})
	if got := strings.Join(mentionStrings(out), "|"); got != "ctxt://entity/project/alpha|ctxt://entity/person/bo|ctxt://entity/org/acme" {
		t.Errorf("mentions = %q", got)
	}
	for _, m := range mentionStrings(out) {
		if label, _ := labelOfMention(t, out, m); label != "" {
			t.Errorf("%s carries label %q; a token has no surface form", m, label)
		}
	}
	// A caller-asserted mention wins over the same entity named by the model.
	out = runLabelled(t, `[{"ns":"org","name":"Acme"}]`, &storage.KnowledgeObject{ID: "o1", RawContent: enGermany + " Acme.",
		Mentions: mentionsOf("ctxt://entity/org/acme")})
	if len(out.Mentions) != 1 {
		t.Errorf("mentions = %v, want the asserted one only", out.Mentions)
	}
}

func TestEntityExtractorV3PromptAsksForStructuredItems(t *testing.T) {
	var got string
	llm := captureLLM{fn: func(p string) { got = p }}
	if _, err := NewEntityExtractorWithLLM(llm).Run(context.Background(), &storage.KnowledgeObject{ID: "o1", RawContent: enGermany}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Identify named entities", "JSON", `"ns"`, `"name"`, "exactly as written"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
}

func TestEntityExtractorIsVersion3(t *testing.T) {
	if v := NewEntityExtractor().Contract().Version; v != 3 {
		t.Errorf("version = %d, want 3: the structured reply and the labels change its output", v)
	}
}

type captureLLM struct{ fn func(string) }

func (c captureLLM) Name() string { return "capture" }
func (c captureLLM) Generate(_ context.Context, p string) (string, error) {
	c.fn(p)
	return "[]", nil
}
