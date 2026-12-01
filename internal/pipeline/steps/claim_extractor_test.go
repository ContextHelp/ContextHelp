package steps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// claimLLM answers each call with fn(window), where window is the passage
// the prompt carries.
type claimLLM struct {
	mu    sync.Mutex
	calls *int
	fn    func(window string) (string, error)
}

func (l *claimLLM) Name() string { return "claim-fake" }
func (l *claimLLM) Generate(ctx context.Context, prompt string) (string, error) {
	l.mu.Lock()
	*l.calls++
	l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	_, window, _ := strings.Cut(prompt, "\nPassage:\n")
	return l.fn(window)
}

func newClaimLLM(fn func(window string) (string, error)) (*claimLLM, *int) {
	n := 0
	return &claimLLM{calls: &n, fn: fn}, &n
}

// jsonClaims renders items as the reply of a model.
func jsonClaims(items ...claimItem) string {
	b, _ := json.Marshal(items)
	return string(b)
}

const (
	frDoc = "L'Allemagne a annoncé en mars 2021 un plan de rénovation des écoles publiques.\n" +
		"Le budget total s'élève à 12 milliards d'euros, répartis sur cinq ans.\n" +
		"La date de remise du rapport final n'est pas encore fixée."
	frQuote1 = "L'Allemagne a annoncé en mars 2021 un plan de rénovation des écoles publiques."
	frQuote2 = "Le budget total s'élève à 12 milliards d'euros, répartis sur cinq ans."
)

func claimDraft(raw string) *storage.KnowledgeObject {
	return &storage.KnowledgeObject{ID: "obj1", RawContent: raw, CreatedAt: time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)}
}

func claimsOf(t *testing.T, o *storage.KnowledgeObject) []storage.Claim {
	t.Helper()
	return o.Claims()
}

// AC-A: every claim quote is a substring of the source at its offsets; a
// paraphrase is dropped.
func TestClaimExtractor_QuoteIsTheSourceAtItsOffsets(t *testing.T) {
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(
			claimItem{Proposition: "L'Allemagne a lancé un plan de rénovation des écoles", Quote: frQuote1, Kind: "event", AsOf: "2021-03"},
			claimItem{Proposition: "Le budget est de 12 milliards", Quote: frQuote2, Kind: "fact"},
			claimItem{Proposition: "Le rapport n'a pas de date", Quote: "Le rapport final n'a pas encore de date de remise.", Kind: "open_question"},
		), nil
	})
	d := claimDraft(frDoc)
	out, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	cs := claimsOf(t, out)
	if len(cs) != 2 {
		t.Fatalf("claims = %d, want 2 (the paraphrase dropped): %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Verify(frDoc) {
			t.Errorf("claim %s: quote %q is not the source at [%d,%d)", c.ID, c.Quote, c.QuoteStart, c.QuoteEnd)
		}
		if c.Lang != "fr" || c.StableKey == "" {
			t.Errorf("claim %s: lang %q stable_key %q", c.ID, c.Lang, c.StableKey)
		}
	}
	if cs[0].Quote != frQuote1 || cs[0].Kind != "event" || cs[1].Kind != "fact" {
		t.Errorf("claims = %+v", cs)
	}
	if cs[0].Proposition != "L'Allemagne a lancé un plan de rénovation des écoles" {
		t.Errorf("proposition = %q: it stays in the passage's language", cs[0].Proposition)
	}
	// Offsets count characters, not bytes: the second quote sits after
	// accented characters.
	i := strings.Index(frDoc, frQuote2)
	if i < 0 {
		t.Fatal("fixture: second quote is not in the document")
	}
	if want := utf8.RuneCountInString(frDoc[:i]); cs[1].QuoteStart != want {
		t.Errorf("quote_start = %d, want %d (characters)", cs[1].QuoteStart, want)
	}
}

func TestClaimExtractor_QuoteOfLooseWhitespaceKeepsTheSourceText(t *testing.T) {
	// The model joined a line break with a space: still the same text.
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(claimItem{Proposition: "Budget et durée", Quote: "Le budget total s'élève à 12 milliards d'euros, répartis sur cinq ans. La date de remise du rapport final n'est pas encore fixée."}), nil
	})
	out, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(frDoc))
	cs := claimsOf(t, out)
	if len(cs) != 1 {
		t.Fatalf("claims = %+v", cs)
	}
	if !strings.Contains(cs[0].Quote, "\n") || !cs[0].Verify(frDoc) {
		t.Errorf("stored quote %q must be the source text itself, newline included", cs[0].Quote)
	}
}

func TestClaimExtractor_DropsShortOrEmptyOrDuplicate(t *testing.T) {
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(
			claimItem{Proposition: "x", Quote: "Le budget"},               // too short to anchor
			claimItem{Proposition: "", Quote: frQuote2},                   // no proposition
			claimItem{Proposition: "Budget", Quote: "“" + frQuote2 + "”"}, // quotation marks trimmed, kept
			claimItem{Proposition: "Budget bis", Quote: frQuote2},         // same statement
		), nil
	})
	out, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(frDoc))
	if cs := claimsOf(t, out); len(cs) != 1 || cs[0].Proposition != "Budget" {
		t.Fatalf("claims = %+v, want the one statement once", cs)
	}
}

func TestClaimExtractor_NoOpWithoutAModel(t *testing.T) {
	for name, llm := range map[string]providers.LLMProvider{"nil": nil, "stub": providers.NewStubLLMProvider()} {
		d := claimDraft(frDoc)
		out, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), d)
		if err != nil || out.Graph != nil || out.Metadata != nil {
			t.Errorf("%s: step changed the draft: graph %+v, metadata %v, err %v", name, out.Graph, out.Metadata, err)
		}
	}
	if out, err := NewClaimExtractor().Run(context.Background(), claimDraft(frDoc)); err != nil || out.Graph != nil {
		t.Errorf("no provider: graph %+v err %v", out.Graph, err)
	}
	// A draft with no ID has no node to hang a claim on.
	llm, calls := newClaimLLM(func(string) (string, error) { return "[]", nil })
	d := claimDraft(frDoc)
	d.ID = ""
	if _, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), d); err != nil || *calls != 0 {
		t.Errorf("draft without ID: err %v, %d model calls", err, *calls)
	}
}

// longDoc is n paragraphs of about 700 characters each, every sentence
// distinct, so a doc of 20 paragraphs spans several windows.
func longDoc(n int) string {
	var b strings.Builder
	for p := 0; p < n; p++ {
		for s := 0; s < 7; s++ {
			fmt.Fprintf(&b, "Sentence number %d of paragraph %d states fact %d about the project in plain words. ", s, p, p*7+s)
		}
		b.WriteString("\n\n")
	}
	return b.String()
}

// firstSentence is the first sentence of window.
func firstSentence(window string) string {
	w := strings.TrimSpace(window)
	if i := strings.Index(w, ". "); i >= 0 {
		return w[:i+1]
	}
	return w
}

// The claims cover the whole document within the caps, not its head.
func TestClaimExtractor_ReadsEveryWindowUpToTheCap(t *testing.T) {
	doc := longDoc(18) // about 12.6k characters: five windows
	llm, calls := newClaimLLM(func(w string) (string, error) {
		return jsonClaims(claimItem{Proposition: "Claim of window", Quote: firstSentence(w)}), nil
	})
	out, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(doc))
	if err != nil {
		t.Fatal(err)
	}
	cs := claimsOf(t, out)
	if *calls < 4 || len(cs) != *calls {
		t.Fatalf("%d model calls, %d claims: one window one claim expected", *calls, len(cs))
	}
	last := cs[len(cs)-1]
	if last.QuoteStart < len(doc)-DefaultClaimWindowChars || !last.Verify(doc) {
		t.Errorf("last claim starts at %d: the tail of the document was not read (or the quote is off)", last.QuoteStart)
	}
	if _, truncated := out.Metadata[storage.MetaClaimsTruncated]; truncated {
		t.Errorf("a document inside the caps is not truncated: %v", out.Metadata)
	}
}

func TestClaimExtractor_WindowCapIsRecorded(t *testing.T) {
	doc := longDoc(60) // far more than eight windows
	llm, calls := newClaimLLM(func(w string) (string, error) {
		return jsonClaims(claimItem{Proposition: "p", Quote: firstSentence(w)}), nil
	})
	out, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(doc))
	if *calls != DefaultClaimMaxWindows {
		t.Errorf("model calls = %d, want the cap %d", *calls, DefaultClaimMaxWindows)
	}
	if out.Metadata[storage.MetaClaimsTruncated] != true || out.Metadata[storage.MetaClaimsCappedBy] != storage.ClaimCapWindows {
		t.Errorf("metadata = %v, want claims_truncated by windows", out.Metadata)
	}
}

func TestClaimExtractor_ClaimCapIsRecorded(t *testing.T) {
	doc := longDoc(40)
	llm, _ := newClaimLLM(func(w string) (string, error) {
		var items []claimItem
		for _, s := range strings.SplitAfter(w, ". ")[:6] {
			if q := strings.TrimSpace(s); len(q) > 20 {
				items = append(items, claimItem{Proposition: "p", Quote: q})
			}
		}
		return jsonClaims(items...), nil
	})
	out, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(doc))
	if n := len(claimsOf(t, out)); n != DefaultClaimMaxClaims {
		t.Errorf("claims = %d, want the cap %d", n, DefaultClaimMaxClaims)
	}
	if out.Metadata[storage.MetaClaimsTruncated] != true || out.Metadata[storage.MetaClaimsCappedBy] != storage.ClaimCapClaims {
		t.Errorf("metadata = %v, want claims_truncated by claims", out.Metadata)
	}
}

func TestClaimExtractor_RerunClearsAStaleTruncationAndAddsNoDuplicate(t *testing.T) {
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(claimItem{Proposition: "Budget", Quote: frQuote2}), nil
	})
	d := claimDraft(frDoc)
	d.Metadata = map[string]any{storage.MetaClaimsTruncated: true, storage.MetaClaimsCappedBy: "windows"}
	ex := NewClaimExtractorWithLLM(llm)
	out, _ := ex.Run(context.Background(), d)
	out, _ = ex.Run(context.Background(), out)
	if _, ok := out.Metadata[storage.MetaClaimsTruncated]; ok {
		t.Errorf("stale claims_truncated survived: %v", out.Metadata)
	}
	if n := len(claimsOf(t, out)); n != 1 {
		t.Errorf("claims = %d after two runs, want 1", n)
	}
}

func TestClaimExtractor_UnusableAndCutOffReplies(t *testing.T) {
	cases := map[string]struct {
		reply string
		want  int
	}{
		"prose":        {"I could not find any claims, sorry.", 0},
		"empty":        {"", 0},
		"none":         {"[]", 0},
		"think block":  {"<think>[x]</think>" + `[{"proposition":"B","quote":"` + frQuote2 + `"}]`, 1},
		"cut off":      {`[{"proposition":"B","quote":"` + frQuote2 + `"},{"proposition":"C","quo`, 1},
		"object form":  {`{"claims":[{"proposition":"B","quote":"` + frQuote2 + `"}]}`, 1},
		"code fence":   {"```json\n" + `[{"proposition":"B","quote":"` + frQuote2 + `"}]` + "\n```", 1},
		"wrong shapes": {`[1, "a", {"quote": 3}]`, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			llm, _ := newClaimLLM(func(string) (string, error) { return c.reply, nil })
			out, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(frDoc))
			if err != nil {
				t.Fatalf("a bad reply must not fail ingestion: %v", err)
			}
			if n := len(claimsOf(t, out)); n != c.want {
				t.Errorf("claims = %d, want %d", n, c.want)
			}
		})
	}
}

func TestClaimExtractor_ModelFailureLosesTheWindowNotTheObject(t *testing.T) {
	doc := longDoc(18)
	calls := 0
	llm, _ := newClaimLLM(func(w string) (string, error) {
		calls++
		if calls == 2 {
			return "", errors.New("boom")
		}
		return jsonClaims(claimItem{Proposition: "p", Quote: firstSentence(w)}), nil
	})
	out, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(doc))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(claimsOf(t, out)); n < 3 {
		t.Errorf("claims = %d: one failed window must not stop the rest", n)
	}
}

func TestClaimExtractor_GivesUpAfterConsecutiveFailures(t *testing.T) {
	llm, calls := newClaimLLM(func(string) (string, error) { return "", errors.New("down") })
	out, err := NewClaimExtractorWithLLM(llm).Run(context.Background(), claimDraft(longDoc(40)))
	if err != nil {
		t.Fatal(err)
	}
	if *calls != claimFailureLimit || len(claimsOf(t, out)) != 0 {
		t.Errorf("%d calls, want %d before giving up", *calls, claimFailureLimit)
	}
}

func TestClaimExtractor_HonoursContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	llm, calls := newClaimLLM(func(w string) (string, error) {
		cancel() // the caller gives up during the first call
		return jsonClaims(claimItem{Proposition: "p", Quote: firstSentence(w)}), nil
	})
	_, err := NewClaimExtractorWithLLM(llm).Run(ctx, claimDraft(longDoc(40)))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if *calls != 1 {
		t.Errorf("%d model calls after cancel, want 1", *calls)
	}
}

func TestClaimExtractor_EntitiesAreTheMentionsTheClaimIsAbout(t *testing.T) {
	d := claimDraft(frDoc)
	d.Graph = &storage.ObjectGraph{Nodes: []storage.GraphNode{
		{ID: "obj1/entity_mention/0", NodeType: storage.NodeTypeEntityMention, Label: "ctxt://entity/concept/allemagne",
			Metadata: map[string]any{MetaEntityLabel: "Allemagne"}},
		{ID: "obj1/entity_mention/1", NodeType: storage.NodeTypeEntityMention, Label: "ctxt://entity/org/commission",
			Metadata: map[string]any{MetaEntityLabel: "Commission"}},
	}}
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(
			claimItem{Proposition: "Plan", Quote: frQuote1, Entities: []string{"Allemagne", "Inconnue SA"}},
			claimItem{Proposition: "Budget", Quote: frQuote2},
		), nil
	})
	out, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), d)
	cs := claimsOf(t, out)
	if len(cs) != 2 {
		t.Fatalf("claims = %+v", cs)
	}
	if len(cs[0].Entities) != 1 || cs[0].Entities[0] != "concept/allemagne" {
		t.Errorf("entities of claim 0 = %v, want only the mention the object has", cs[0].Entities)
	}
	if len(cs[1].Entities) != 0 {
		t.Errorf("entities of claim 1 = %v, want none", cs[1].Entities)
	}
	rows := storage.ClaimIndexRows(out)
	if len(rows) != 2 || rows[0].EntitySlug != "concept/allemagne" || rows[1].EntitySlug != "" {
		t.Errorf("index rows = %+v", rows)
	}
}

func TestClaimExtractor_AsOf(t *testing.T) {
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(
			claimItem{Proposition: "Plan", Quote: frQuote1, AsOf: "2021-03"}, // the year is in the quote
			claimItem{Proposition: "Budget", Quote: frQuote2, AsOf: "1999"},  // not written anywhere: not trusted
		), nil
	})
	d := claimDraft(frDoc)
	d.Metadata = map[string]any{"published_at": "2020-06-30T10:00:00Z"}
	out, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), d)
	cs := claimsOf(t, out)
	if cs[0].AsOf != "2021-03" || cs[0].AsOfBasis != storage.ClaimBasisExplicit {
		t.Errorf("claim 0 as_of = %q/%q", cs[0].AsOf, cs[0].AsOfBasis)
	}
	if cs[1].AsOf != "2020-06-30" || cs[1].AsOfBasis != storage.ClaimBasisObject {
		t.Errorf("claim 1 as_of = %q/%q, want the object's date", cs[1].AsOf, cs[1].AsOfBasis)
	}
	d2 := claimDraft(frDoc)
	out2, _ := NewClaimExtractorWithLLM(llm).Run(context.Background(), d2)
	if c := claimsOf(t, out2)[1]; c.AsOf != "2026-11-02" || c.AsOfBasis != storage.ClaimBasisCapture {
		t.Errorf("claim as_of = %q/%q, want the capture date", c.AsOf, c.AsOfBasis)
	}
}

func TestClaimWindows(t *testing.T) {
	doc := longDoc(30)
	ws := claimWindows(doc, 3000)
	if len(ws) < 6 {
		t.Fatalf("windows = %d", len(ws))
	}
	for i, w := range ws {
		if n := utf8.RuneCountInString(doc[w.start:w.end]); n > 3000 {
			t.Errorf("window %d is %d characters", i, n)
		}
		if i > 0 && w.start != ws[i-1].end {
			t.Errorf("window %d starts at %d, previous ends at %d: text skipped or repeated", i, w.start, ws[i-1].end)
		}
	}
	if ws[0].start != 0 || ws[len(ws)-1].end != len(doc) {
		t.Errorf("windows span [%d,%d) of %d", ws[0].start, ws[len(ws)-1].end, len(doc))
	}
	// A cut falls on a paragraph end, not mid-sentence.
	if !strings.HasSuffix(doc[:ws[0].end], "\n\n") {
		t.Errorf("first window ends %q", doc[ws[0].end-12:ws[0].end])
	}
}

func TestClaimWindows_NeverCutInsideACharacter(t *testing.T) {
	doc := strings.Repeat("é", 7000) // no break at all
	for i, w := range claimWindows(doc, 3000) {
		if !utf8.ValidString(doc[w.start:w.end]) {
			t.Fatalf("window %d is not valid UTF-8", i)
		}
	}
	h := "## Titre\n" + strings.Repeat("mot ", 600) + "\n## Suite\n" + strings.Repeat("mot ", 300)
	ws := claimWindows(h, 3000)
	if got := h[ws[0].end:]; !strings.HasPrefix(got, "## Suite") {
		t.Errorf("second window starts %q, want the heading", got[:12])
	}
}

func TestLocateQuote(t *testing.T) {
	w := "Un premier point.\nLe second point,\n  avec une coupure."
	if s, e, exact, ok := locateQuote(w, "Le second point,"); !ok || !exact || w[s:e] != "Le second point," {
		t.Errorf("exact: %d %d %v %v", s, e, exact, ok)
	}
	if s, e, exact, ok := locateQuote(w, "Le second point, avec une coupure."); !ok || exact || w[s:e] != "Le second point,\n  avec une coupure." {
		t.Errorf("loose: %d %d %v %v", s, e, exact, ok)
	}
	if _, _, _, ok := locateQuote(w, "Le deuxième point, avec une coupure."); ok {
		t.Error("a reworded quote must not be found")
	}
}

// A model that answers in another language than the passage's does not
// translate the label: the quote, which is in the passage's language, is
// the proposition then. A proposition too short to name a language stays.
func TestClaimExtractor_PropositionStaysInThePassageLanguage(t *testing.T) {
	var reports []ClaimWindowReport
	llm, _ := newClaimLLM(func(string) (string, error) {
		return jsonClaims(
			claimItem{Proposition: "The total budget is twelve billion euros and it is spread over the next five years of the plan", Quote: frQuote2},
			claimItem{Proposition: "Plan de rénovation", Quote: frQuote1},
		), nil
	})
	out, _ := NewClaimExtractorWithLLM(llm, WithClaimObserver(func(r ClaimWindowReport) { reports = append(reports, r) })).
		Run(context.Background(), claimDraft(frDoc))
	cs := claimsOf(t, out)
	if len(cs) != 2 {
		t.Fatalf("claims = %+v", cs)
	}
	if cs[0].Proposition != frQuote2 {
		t.Errorf("a translated proposition = %q, want the quote", cs[0].Proposition)
	}
	if cs[1].Proposition != "Plan de rénovation" {
		t.Errorf("a proposition in the passage's language = %q, want it kept", cs[1].Proposition)
	}
	if len(reports) != 1 || reports[0].LangFixed != 1 {
		t.Errorf("reports = %+v, want one fixed proposition", reports)
	}
	if p := claimPrompt(frDoc); !strings.Contains(p, "in French") {
		t.Errorf("the prompt does not tell the model the passage's language:\n%s", p)
	}
}
