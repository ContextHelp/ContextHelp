package steps

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// recordingLLM keeps the last prompt and reply of a live provider.
type recordingLLM struct {
	providers.LLMProvider
	reply string
	err   error
}

func (r *recordingLLM) Generate(ctx context.Context, p string) (string, error) {
	out, err := r.LLMProvider.Generate(ctx, p)
	r.reply, r.err = out, err
	return out, err
}

// liveDoc is one document of the live run: what the extractor named and
// the raw model reply.
type liveDoc struct {
	ID       string   `json:"id"`
	Reply    string   `json:"reply"`
	Err      string   `json:"err,omitempty"`
	Mentions []string `json:"mentions"`
	Labels   []string `json:"labels"`
	Types    []string `json:"types"`
}

// TestEntityExtractorLive runs the extractor over every .txt file of
// EXTRACT_LIVE_TEXT_DIR against a local Ollama and writes one JSON line per
// document to EXTRACT_LIVE_OUT. It is skipped unless EXTRACT_LIVE_OLLAMA is set.
func TestEntityExtractorLive(t *testing.T) {
	endpoint := os.Getenv("EXTRACT_LIVE_OLLAMA")
	dir, out := os.Getenv("EXTRACT_LIVE_TEXT_DIR"), os.Getenv("EXTRACT_LIVE_OUT")
	if endpoint == "" || dir == "" || out == "" {
		t.Skip("EXTRACT_LIVE_OLLAMA, EXTRACT_LIVE_TEXT_DIR and EXTRACT_LIVE_OUT are not all set")
	}
	model := os.Getenv("EXTRACT_LIVE_LLM_MODEL")
	if model == "" {
		model = "qwen3:4b-instruct-2507-q4_K_M"
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no texts in %s: %v", dir, err)
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	for _, p := range files {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		rec := &recordingLLM{LLMProvider: providers.NewOllamaLLMProvider(endpoint, model)}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		d := &storage.KnowledgeObject{ID: "live", Type: "text", RawContent: string(raw)}
		got, err := NewEntityExtractorWithLLM(rec).Run(ctx, d)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		doc := liveDoc{ID: strings.TrimSuffix(filepath.Base(p), ".txt"), Reply: rec.reply}
		if rec.err != nil {
			doc.Err = rec.err.Error()
		}
		for _, u := range got.Mentions {
			doc.Mentions = append(doc.Mentions, u.String())
			if n := got.Graph.MentionNode(u.String()); n != nil {
				l, _ := n.Metadata[MetaEntityLabel].(string)
				ty, _ := n.Metadata[MetaEntityType].(string)
				doc.Labels, doc.Types = append(doc.Labels, l), append(doc.Types, ty)
			}
		}
		if err := enc.Encode(doc); err != nil {
			t.Fatal(err)
		}
	}
}
