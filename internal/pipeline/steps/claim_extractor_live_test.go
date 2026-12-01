package steps

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// TestClaimExtractorLive reads every *.txt file of LIVE_CLAIMS_DIR
// through a local Ollama model and prints, per document, the claims kept,
// the share of quotes that were character for character in their window
// before the substring filter, and the time. It never runs unless the
// directory is named:
//
//	LIVE_CLAIMS_DIR=/path/to/texts LIVE_CLAIMS_OLLAMA=http://127.0.0.1:11435 \
//	LIVE_CLAIMS_MODEL=qwen3:4b-instruct-2507-q4_K_M go test -tags fts5 -run ClaimExtractorLive -v ./internal/pipeline/steps/
func TestClaimExtractorLive(t *testing.T) {
	dir := os.Getenv("LIVE_CLAIMS_DIR")
	if dir == "" {
		t.Skip("LIVE_CLAIMS_DIR not set")
	}
	endpoint := os.Getenv("LIVE_CLAIMS_OLLAMA")
	model := os.Getenv("LIVE_CLAIMS_MODEL")
	if endpoint == "" || model == "" {
		t.Fatal("LIVE_CLAIMS_OLLAMA and LIVE_CLAIMS_MODEL are required")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	if len(files) == 0 {
		t.Fatalf("no *.txt in %s", dir)
	}
	llm := providers.NewOllamaLLMProvider(endpoint, model)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var windows, proposed, verbatim, recovered, failed, langFixed int
		var callTime time.Duration
		ex := NewClaimExtractorWithLLM(llm, WithClaimObserver(func(r ClaimWindowReport) {
			windows++
			proposed += r.Proposed
			verbatim += r.Verbatim
			recovered += r.Recovered
			langFixed += r.LangFixed
			callTime += r.Duration
			if r.Err != nil {
				failed++
			}
			fmt.Printf("  window %d: proposed %d, verbatim %d, recovered %d, kept %d, %s, err=%v\n",
				r.Window, r.Proposed, r.Verbatim, r.Recovered, r.Kept, r.Duration.Round(time.Second), r.Err)
		}))
		d := &storage.KnowledgeObject{ID: "live1", RawContent: string(raw), CreatedAt: time.Now()}
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		out, err := ex.Run(ctx, d)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		cs := out.Claims()
		for _, c := range cs {
			if !c.Verify(string(raw)) {
				t.Errorf("%s: claim %s does not verify at its offsets", f, c.ID)
			}
		}
		pct := 0.0
		if proposed > 0 {
			pct = 100 * float64(verbatim) / float64(proposed)
		}
		fmt.Printf("%s: %d chars, %d windows (%d failed), proposed %d, verbatim %d (%.0f%%), recovered %d, kept %d claims (%d propositions in the wrong language), truncated=%v/%v, %s total\n",
			filepath.Base(f), len(raw), windows, failed, proposed, verbatim, pct, recovered, len(cs), langFixed,
			out.Metadata[storage.MetaClaimsTruncated], out.Metadata[storage.MetaClaimsCappedBy], time.Since(start).Round(time.Second))
		for i, c := range cs {
			if i >= 3 {
				break
			}
			fmt.Printf("    [%s %s] %s | %q\n", c.Lang, c.Kind, c.Proposition, c.Quote)
		}
	}
}
