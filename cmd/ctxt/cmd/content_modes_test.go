package cmd

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/content"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// cliModel is the in-process model a content command talks to over the
// real API: it answers with reply(prompt) and keeps the prompts it saw.
type cliModel struct {
	mu      sync.Mutex
	prompts []string
	reply   func(prompt string) string
}

func (m *cliModel) Name() string { return "cli-model" }
func (m *cliModel) Generate(_ context.Context, prompt string) (string, error) {
	m.mu.Lock()
	m.prompts = append(m.prompts, prompt)
	m.mu.Unlock()
	if m.reply != nil {
		return m.reply(prompt), nil
	}
	_, rest, _ := strings.Cut(prompt, "[SOURCE id=")
	id, _, _ := strings.Cut(rest, "]")
	return "Generated [ref:" + id + "].", nil
}

func (m *cliModel) seen(s string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.prompts, func(p string) bool { return strings.Contains(p, s) })
}

func contentDB(t *testing.T, m *cliModel, hosted bool) *testDB {
	t.Helper()
	db := setupTestDB(t, dpkmstest.WithKeys(), dpkmstest.WithContentProvider(providers.ContentProvider{LLM: m, Hosted: hosted, ContextChars: 20000}))
	seedReadCorpus(t, db)
	return db
}

// A free instruction runs over the scope through the API: the model sees
// the scoped sources and the printed text carries a checked citation.
func TestContentPromptModeOverAPI(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, false)
	out, err := db.exec("content", "into a 3 slide presentation", "--tagged", "design")
	if err != nil {
		t.Fatalf("content: %v\n%s", err, out)
	}
	if !m.seen("exactly 3 slides") || !m.seen("Usage-based billing") || m.seen("Signup flow practices") {
		t.Errorf("the model was not given the scope and the slide count:\n%v", m.prompts)
	}
	if !strings.Contains(out, "[ref:r-idea]") {
		t.Errorf("output lacks the citation:\n%s", out)
	}
	if strings.Contains(out, "## References") {
		t.Errorf("a slide deck carries no reference table:\n%s", out)
	}
}

func TestContentFormats(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, false)

	out, err := db.exec("content", "write it", "--tagged", "design", "--format", "email")
	if err != nil {
		t.Fatalf("email: %v\n%s", err, out)
	}
	if !m.seen("Subject:") {
		t.Errorf("the email shape was not requested: %v", m.prompts)
	}

	m.reply = func(string) string {
		return `{"title":"Billing","topics":[{"topic":"billing","justification":"usage-based pricing","refs":["r-idea"]}],"body":"Usage billing [ref:r-idea]."}`
	}
	out, err = db.exec("content", "write it", "--tagged", "design", "--format", "json")
	if err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	var env content.Result
	decodeFirstJSON(t, out, &env)
	if env.Title != "Billing" || len(env.Topics) != 1 || env.Topics[0].Name != "billing" ||
		!strings.Contains(env.Body, "[ref:r-idea]") || len(env.Sources) != 1 || !env.Sources[0].Cited || env.Mode != "prompt" {
		t.Errorf("envelope = %+v", env)
	}

	if _, err := db.exec("list", "--format", "slides"); exitOf(err) != output.ExitUsage {
		t.Errorf("list --format slides: exit %d; only content takes slides and email", exitOf(err))
	}
	if _, err := db.exec("content", "x", "--tagged", "design", "--format", "csv"); exitOf(err) != output.ExitUsage {
		t.Errorf("content --format csv: exit %d, want usage", exitOf(err))
	}
}

// No usable model: a named type lists its sources and says it is
// degraded; an instruction fails with exit 70; --no-llm lists quietly.
func TestContentWithoutProvider(t *testing.T) {
	db := setupTestDB(t, dpkmstest.WithKeys())
	seedReadCorpus(t, db)

	out, err := db.exec("content", "brief", "--tagged", "design")
	if err != nil {
		t.Fatalf("named type: %v\n%s", err, out)
	}
	if !strings.Contains(out, "## r-idea") || !strings.Contains(out, "degraded") {
		t.Errorf("want the listing and a degraded note:\n%s", out)
	}

	out, err = db.exec("content", "brief", "--tagged", "design", "--no-llm")
	if err != nil || strings.Contains(out, "degraded") || !strings.Contains(out, "## r-idea") {
		t.Errorf("--no-llm: %v\n%s", err, out)
	}

	out, err = db.exec("content", "into slides", "--tagged", "design")
	if exitOf(err) != output.ExitPrerequisite {
		t.Errorf("instruction without a model: exit %d (%v), want 70\n%s", exitOf(err), err, out)
	}
	out, err = db.exec("content", "brief", "--prompt", "--tagged", "design")
	if exitOf(err) != output.ExitPrerequisite {
		t.Errorf("--prompt with a type word: exit %d (%v), want 70\n%s", exitOf(err), err, out)
	}
}

func TestContentScopeErrors(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, false)
	for _, args := range [][]string{
		{"content", "x"},
		{"content", "brief"},
		{"content", "x", "--collection", "c1"},
		{"content", "x", "--tagged", "+"},
		{"content", "x", "--tagged", "ux", "--new"},
	} {
		if out, err := db.exec(args...); exitOf(err) != output.ExitUsage {
			t.Errorf("%v: exit %d (%v), want 2\n%s", args, exitOf(err), err, out)
		}
	}
	if len(m.prompts) != 0 {
		t.Errorf("a refused request reached the model")
	}
	// An instruction over a scope that selects nothing has nothing to write from.
	if _, err := db.exec("content", "x", "--tagged", "no-such-tag"); exitOf(err) != output.ExitNotFound {
		t.Errorf("empty selection: exit %d, want 3", exitOf(err))
	}
}

// A hosted model is never sent personal or encrypted objects, end to end.
func TestContentHostedEgressOverAPI(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, true)
	seedObj(t, db, &storage.KnowledgeObject{ID: "h-pub", Type: "note", Status: "active", RawContent: "PUBLIC-BODY", TextContent: "PUBLIC-BODY", Tags: []storage.Tag{{Label: "hosted"}}})
	seedObj(t, db, &storage.KnowledgeObject{ID: "h-per", Type: "note", Status: "active", RawContent: "PERSONAL-BODY", TextContent: "PERSONAL-BODY", Tags: []storage.Tag{{Label: "hosted"}}, Classes: []string{"personal"}})
	seedObj(t, db, &storage.KnowledgeObject{ID: "h-enc", Type: "note", Status: "active", RawContent: "SEALED-BODY", TextContent: "SEALED-BODY", Tags: []storage.Tag{{Label: "hosted"}}, Encrypted: true})
	out, err := db.exec("content", "write it", "--tagged", "hosted")
	if err != nil {
		t.Fatalf("content: %v\n%s", err, out)
	}
	if !m.seen("PUBLIC-BODY") || m.seen("PERSONAL-BODY") || m.seen("SEALED-BODY") || m.seen("id=h-per") || m.seen("id=h-enc") {
		t.Errorf("a hosted model was sent private objects:\n%v", m.prompts)
	}
	if !strings.Contains(out, "2 left out") {
		t.Errorf("the dropped count is not reported:\n%s", out)
	}
}

// --save stores a private generated object over the API: no tag the
// caller did not give, derives_from edges, the sources' classes.
func TestContentSaveOverAPI(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, false)
	out, err := db.exec("content", "write it", "--tagged", "design", "--save", "--tag", "needs-review")
	if err != nil {
		t.Fatalf("save: %v\n%s", err, out)
	}
	gen, _, err := db.Driver.Objects().List(context.Background(), storage.ObjectFilter{Type: "generated"})
	if err != nil || len(gen) != 1 {
		t.Fatalf("generated objects = %d, %v", len(gen), err)
	}
	g := gen[0]
	if len(g.Tags) != 1 || g.Tags[0].Label != "needs-review" || !strings.Contains(out, g.ID) {
		t.Errorf("tags = %+v, output:\n%s", g.Tags, out)
	}
	edges, err := db.Driver.Edges().ListFrom(context.Background(), "object", g.ID)
	if err != nil || len(edges) != 1 || edges[0].ToID != "r-idea" || edges[0].EdgeType != storage.EdgeTypeDerivedFrom {
		t.Errorf("edges = %+v, %v", edges, err)
	}
	// Left out of the next scope.
	m.prompts = nil
	if _, err := db.exec("content", "again", "--tagged", "needs-review"); exitOf(err) != output.ExitNotFound {
		t.Errorf("generated objects fed back as source: exit %d", exitOf(err))
	}
}

// The route needs content:generate, held by admin keys only.
func TestContentScopesOverAPI(t *testing.T) {
	m := &cliModel{}
	db := contentDB(t, m, false)
	for _, role := range []string{dpkmstest.RoleWriter, dpkmstest.RoleReader} {
		db.useRole(t, role)
		if out, err := db.exec("content", "x", "--tagged", "design"); exitOf(err) != output.ExitUnauthorized {
			t.Errorf("%s: exit %d (%v), want 5\n%s", role, exitOf(err), err, out)
		}
	}
	if len(m.prompts) != 0 {
		t.Error("a key without content:generate reached the model")
	}
}

func storageGenerated() storage.ObjectFilter { return storage.ObjectFilter{Type: "generated"} }
