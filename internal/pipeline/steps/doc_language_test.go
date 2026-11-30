package steps

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// promptLLM records the prompts it is sent and replies with reply.
type promptLLM struct {
	mu      sync.Mutex
	reply   string
	prompts []string
}

func (p *promptLLM) Name() string { return "prompt-recorder" }
func (p *promptLLM) Generate(_ context.Context, prompt string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prompts = append(p.prompts, prompt)
	return p.reply, nil
}

const (
	frDocument = `La Révolution française est une période de bouleversements sociaux et politiques dans l'histoire de France, qui commence en 1789. Les États généraux sont convoqués pour répondre à la crise financière, mais les députés du tiers état se déclarent Assemblée nationale. Le peuple de Paris prend la Bastille.`
	enDocument = `The French Revolution was a period of political and societal change in France that began with the Estates General of 1789. Many of its ideas are considered fundamental principles of liberal democracy, and its values remain central to modern political discourse.`
)

func TestGraphExtractorPromptCarriesDocumentLanguage(t *testing.T) {
	for _, c := range []struct{ name, doc, want, not string }{
		{"french", frDocument, "in French, the language of the text", "in English, the language"},
		{"english", enDocument, "in English, the language of the text", "in French, the language"},
	} {
		llm := &promptLLM{reply: `{"summary":"x","topics":[]}`}
		ko := &storage.KnowledgeObject{ID: "o", RawContent: c.doc}
		if _, err := NewGraphExtractorWithLLM(llm).Run(context.Background(), ko); err != nil {
			t.Fatal(err)
		}
		if len(llm.prompts) != 1 || !strings.Contains(llm.prompts[0], c.want) {
			t.Errorf("%s: prompt lacks %q: %v", c.name, c.want, llm.prompts)
			continue
		}
		head, _, _ := strings.Cut(llm.prompts[0], "Content:")
		if strings.Contains(head, c.not) {
			t.Errorf("%s: instruction names the wrong language: %s", c.name, head)
		}
	}
}

func TestTaggerPromptCarriesDocumentLanguage(t *testing.T) {
	for _, c := range []struct{ name, doc, want string }{
		{"french", frDocument, "in French, the language of the text"},
		{"english", enDocument, "in English, the language of the text"},
	} {
		llm := &promptLLM{reply: "revolution, histoire"}
		ko := &storage.KnowledgeObject{ID: "o", RawContent: c.doc}
		if _, err := NewTaggerWithLLM(llm).Run(context.Background(), ko); err != nil {
			t.Fatal(err)
		}
		if len(llm.prompts) != 1 || !strings.Contains(llm.prompts[0], c.want) {
			t.Errorf("%s: prompt lacks %q: %v", c.name, c.want, llm.prompts)
		}
	}
}

func TestPromptsStayPlainWhenLanguageIsUnknown(t *testing.T) {
	llm := &promptLLM{reply: "a, b"}
	ko := &storage.KnowledgeObject{ID: "o", RawContent: strings.Repeat("xq7 zk9 ", 30)}
	if _, err := NewTaggerWithLLM(llm).Run(context.Background(), ko); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(llm.prompts[0], "the language of the text") {
		t.Errorf("unknown language must add no instruction: %s", llm.prompts[0])
	}
}

func TestSectionerSummaryPromptCarriesDocumentLanguage(t *testing.T) {
	for _, c := range []struct{ name, doc, want string }{
		{"french", frDocument, "in French, the language of the text"},
		{"english", enDocument, "in English, the language of the text"},
	} {
		llm := &promptLLM{reply: "un résumé"}
		ko := &storage.KnowledgeObject{ID: "o", RawContent: c.doc}
		if _, err := NewSectionerWithLLM(llm).Run(context.Background(), ko); err != nil {
			t.Fatal(err)
		}
		if len(llm.prompts) != 1 || !strings.Contains(llm.prompts[0], c.want) {
			t.Errorf("%s: prompt lacks %q: %v", c.name, c.want, llm.prompts)
		}
	}
}

func TestSectionerPromptStaysPlainWhenLanguageIsUnknown(t *testing.T) {
	llm := &promptLLM{reply: "a summary"}
	ko := &storage.KnowledgeObject{ID: "o", RawContent: strings.Repeat("xq7 zk9 ", 40)}
	if _, err := NewSectionerWithLLM(llm).Run(context.Background(), ko); err != nil {
		t.Fatal(err)
	}
	if len(llm.prompts) == 0 || strings.Contains(llm.prompts[0], "the language of the text") {
		t.Errorf("unknown language must add no instruction: %v", llm.prompts)
	}
}
