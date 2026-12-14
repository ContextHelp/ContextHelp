package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// recordLLM records every prompt and answers with reply, or fails with
// an error that echoes the prompt (a provider quoting its input) when
// echoErr is set.
type recordLLM struct {
	mu      sync.Mutex
	reply   string
	echoErr bool
	prompts []string
}

func (l *recordLLM) Generate(_ context.Context, prompt string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prompts = append(l.prompts, prompt)
	if l.echoErr {
		return "", errors.New("provider refused: " + prompt)
	}
	return l.reply, nil
}

func (l *recordLLM) Name() string { return "record-test" }

func (l *recordLLM) sent() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.prompts...)
}

// stuckLLM ignores its context and answers only once release closes.
type stuckLLM struct{ release chan struct{} }

func (l *stuckLLM) Generate(context.Context, string) (string, error) {
	<-l.release
	return "late, never seen", nil
}

func (l *stuckLLM) Name() string { return "stuck-test" }

// promptContent is the draft part of a step prompt.
func promptContent(t *testing.T, prompt string) string {
	t.Helper()
	_, after, ok := strings.Cut(prompt, "Content:\n")
	require.True(t, ok, "prompt has a content section: %q", prompt)
	return after
}

var suggestKinds = []string{SuggestKindTag, SuggestKindMention}

func TestSuggestReportsModelUsed(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)

	res, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle})
	require.NoError(t, err)
	assert.Equal(t, SuggestModelNone, res.Model, "no model configured")

	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, false)(svc)
	for _, kind := range suggestKinds {
		res, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: kind, Content: suggestArticle})
		require.NoError(t, err)
		assert.Equal(t, SuggestModelLocal, res.Model, kind)
	}
	n := len(llm.sent())
	res, err = svc.Suggest(ownerCtx(), SuggestRequest{Kind: SuggestKindTag, Query: "go"})
	require.NoError(t, err)
	assert.Equal(t, SuggestModelLocal, res.Model, "a query names the model a draft would go to")
	res, err = svc.Suggest(ownerCtx(), SuggestRequest{Kind: SuggestKindMention, Content: "short"})
	require.NoError(t, err)
	assert.Equal(t, SuggestModelNone, res.Model, "text too short for the extractor's model call")
	assert.Len(t, llm.sent(), n)
}

// A restricted viewer (a shared principal, a third-party key) never
// drives the owner's model: its suggestions are matches only.
func TestSuggestModelIsOwnerOnly(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &recordLLM{reply: "Go, zebrafish"}
	WithSuggestModel(llm, false)(svc)

	for _, kind := range suggestKinds {
		res, err := svc.Suggest(restrictedCtx(), SuggestRequest{Kind: kind, Content: suggestArticle})
		require.NoError(t, err, kind)
		assert.Equal(t, SuggestModelNone, res.Model, kind)
		for _, r := range res.Rows {
			assert.True(t, r.Existing, "%s: match-only, got new %q", kind, r.Value)
		}
	}
	assert.Empty(t, llm.sent(), "restricted viewer reached the model")
}

// A hosted providers.llm backend is asked only with
// providers.suggest.allow_hosted; a local one by default.
func TestSuggestHostedModelNeedsAllowHosted(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, true)(svc)

	for _, kind := range suggestKinds {
		res, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: kind, Content: suggestArticle})
		require.NoError(t, err)
		assert.Equal(t, SuggestModelNone, res.Model, kind)
	}
	assert.Empty(t, llm.sent(), "hosted model asked without allow_hosted")

	svc.Cfg.Providers.Suggest.AllowHosted = true
	for _, kind := range suggestKinds {
		res, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: kind, Content: suggestArticle})
		require.NoError(t, err)
		assert.Equal(t, SuggestModelHosted, res.Model, kind)
	}
	assert.Len(t, llm.sent(), 2)
}

// The server redacts secret shapes from the draft before any model
// call, whatever the client did.
func TestSuggestRedactsBeforeModel(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, false)(svc)
	const (
		awsKey = "AKIAIOSFODNN7EXAMPLE"
		ghPAT  = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	)
	for _, kind := range suggestKinds {
		_, err := svc.Suggest(ownerCtx(), SuggestRequest{
			Kind: kind, Title: "creds " + awsKey, Content: suggestArticle + " token " + ghPAT,
		})
		require.NoError(t, err)
	}
	prompts := llm.sent()
	require.Len(t, prompts, 2)
	for _, p := range prompts {
		assert.NotContains(t, p, awsKey)
		assert.NotContains(t, p, ghPAT)
		assert.Contains(t, p, "AWS_ACCESS_KEY_REDACTED")
	}
}

// What the model is sent is bounded per call (tags 1,000 bytes,
// mentions 2,000), cut on a rune boundary, and never holds the URL.
func TestSuggestModelPromptBoundedWithoutURL(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	const url = "https://canary-host.example/secret-path"
	content := strings.Repeat("Go concurrency é日 ", 1000)
	limits := map[string]int{SuggestKindTag: steps.TaggerLLMInputBytes, SuggestKindMention: steps.EntityLLMInputBytes}
	for _, kind := range suggestKinds {
		llm := &recordLLM{reply: "Go"}
		WithSuggestModel(llm, false)(svc)
		_, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: kind, Title: "A title", Content: content, URL: url})
		require.NoError(t, err)
		prompts := llm.sent()
		require.Len(t, prompts, 1, kind)
		got := promptContent(t, prompts[0])
		assert.LessOrEqual(t, len(got), limits[kind], kind)
		assert.True(t, utf8.ValidString(prompts[0]), kind)
		assert.True(t, strings.HasPrefix(got, "A title\n\n"), "%s: title leads the draft", kind)
		assert.NotContains(t, prompts[0], "canary-host", kind)
	}
}

// A model past the cap is cut off, even one that ignores its context;
// the request still returns the match-only rows.
func TestSuggestSlowModelCutOffAtCap(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &stuckLLM{release: make(chan struct{})}
	t.Cleanup(func() { close(llm.release) })
	WithSuggestModel(llm, false)(svc)
	WithSuggestModelTimeout(50 * time.Millisecond)(svc)

	for _, kind := range suggestKinds {
		start := time.Now()
		res, err := svc.Suggest(ownerCtx(), SuggestRequest{Kind: kind, Content: suggestArticle})
		elapsed := time.Since(start)
		require.NoError(t, err)
		assert.Less(t, elapsed, 500*time.Millisecond, "%s: cut off at the cap", kind)
		require.NotEmpty(t, res.Rows, kind)
		for _, r := range res.Rows {
			assert.True(t, r.Existing, "%s: match-only, got %q", kind, r.Value)
		}
		assert.Equal(t, SuggestModelLocal, res.Model, "%s: the draft was sent", kind)
	}
}

// No log line, Debug included, carries the draft: not on success, not
// when the model fails echoing its prompt, not past the cap.
func TestSuggestLogsNoDraft(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	const canary = "zqcanaryvx"
	req := func(kind string) SuggestRequest {
		return SuggestRequest{
			Kind: kind, Title: canary, URL: "https://example.com/" + canary,
			Content: suggestArticle + " " + canary,
		}
	}
	stuck := &stuckLLM{release: make(chan struct{})}
	t.Cleanup(func() { close(stuck.release) })
	for name, llm := range map[string]interface {
		Generate(context.Context, string) (string, error)
		Name() string
	}{
		"ok":      &recordLLM{reply: "Go, " + canary},
		"failing": &recordLLM{echoErr: true},
		"stuck":   stuck,
	} {
		svc := newTestService(t)
		seedSuggest(t, svc)
		WithSuggestModel(llm, false)(svc)
		WithSuggestModelTimeout(30 * time.Millisecond)(svc)
		for _, kind := range suggestKinds {
			_, err := svc.Suggest(ownerCtx(), req(kind))
			require.NoError(t, err, "%s %s", name, kind)
		}
	}
	assert.NotContains(t, buf.String(), canary)
}

// SuggestDraftModel is the model a draft from this caller would be sent
// to, told before any draft is sent; asking it never calls the model.
func TestSuggestDraftModelForCaller(t *testing.T) {
	svc := newTestService(t)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(ownerCtx()), "no model configured")

	WithSuggestModel(providers.NewStubLLMProvider(), false)(svc)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(ownerCtx()), "stub is no model")

	llm := &recordLLM{reply: "Go"}
	WithSuggestModel(llm, false)(svc)
	assert.Equal(t, SuggestModelLocal, svc.SuggestDraftModel(ownerCtx()), "owner, local")
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(restrictedCtx()), "restricted caller")
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(context.Background()), "no viewer")

	WithSuggestModel(llm, true)(svc)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(ownerCtx()), "hosted without allow_hosted")
	svc.Cfg.Providers.Suggest.AllowHosted = true
	assert.Equal(t, SuggestModelHosted, svc.SuggestDraftModel(ownerCtx()), "hosted with allow_hosted")
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(restrictedCtx()), "restricted caller, hosted")

	assert.Empty(t, llm.sent(), "asking which model never calls it")
}

// embedderReport is a SuggestEmbedder answering ok and hosted, counting
// its calls.
func embedderReport(ok, hosted bool, calls *int) SuggestEmbedder {
	return func(context.Context) (bool, bool) {
		*calls++
		return ok, hosted
	}
}

// The embedding kind is the embedder related and seen-before would use
// on a draft from the caller: owner only, and a hosted one only with
// providers.suggest.allow_hosted, the flag the suggest model shares.
func TestSuggestDraftEmbeddingForCaller(t *testing.T) {
	svc := newTestService(t)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(ownerCtx()), "no embedder configured")

	var calls int
	WithSuggestEmbedder(embedderReport(false, false, &calls))(svc)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(ownerCtx()), "no usable embedder")

	WithSuggestEmbedder(embedderReport(true, false, &calls))(svc)
	assert.Equal(t, SuggestModelLocal, svc.SuggestDraftEmbedding(ownerCtx()), "owner, local")
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(restrictedCtx()), "restricted caller")
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(context.Background()), "no viewer")

	WithSuggestEmbedder(embedderReport(true, true, &calls))(svc)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(ownerCtx()), "hosted without allow_hosted")
	svc.Cfg.Providers.Suggest.AllowHosted = true
	assert.Equal(t, SuggestModelHosted, svc.SuggestDraftEmbedding(ownerCtx()), "hosted with allow_hosted")
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(restrictedCtx()), "restricted caller, hosted")
	assert.Positive(t, calls)
}

// The two kinds are judged apart: a local model beside a hosted
// embedder, and the other way round.
func TestSuggestKindsReportedApart(t *testing.T) {
	svc := newTestService(t)
	var calls int
	WithSuggestModel(&recordLLM{reply: "Go"}, false)(svc)
	WithSuggestEmbedder(embedderReport(true, true, &calls))(svc)
	assert.Equal(t, SuggestModelLocal, svc.SuggestDraftModel(ownerCtx()))
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftEmbedding(ownerCtx()))

	WithSuggestModel(&recordLLM{reply: "Go"}, true)(svc)
	WithSuggestEmbedder(embedderReport(true, false, &calls))(svc)
	assert.Equal(t, SuggestModelNone, svc.SuggestDraftModel(ownerCtx()))
	assert.Equal(t, SuggestModelLocal, svc.SuggestDraftEmbedding(ownerCtx()))
}
