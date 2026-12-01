package compose_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// The writer's prompt is replayed from a cassette recorded against the
// local model, with a French and an English statement about one subject and
// a French output language. Replay matches the request body, so a change to
// the prompt fails here until the cassette is recorded again:
//
//	XRR_MODE=record XRR_OLLAMA_UPSTREAM=http://127.0.0.1:11435 \
//	  go test -tags fts5 -count=1 -run Cassette ./internal/compose/
//
// The model must be pulled where it records: qwen3:4b-instruct-2507-q4_K_M.
// What the test asserts holds for any reply the model gives: the credits
// and quotes are the stored ones whatever it wrote.
const writerModel = "qwen3:4b-instruct-2507-q4_K_M"

func cassetteSet() *consolidate.KnowledgeSet {
	ev := func(obj, claim, quote, lang, date string, start int) consolidate.Evidence {
		return consolidate.Evidence{ObjectID: obj, ClaimID: claim, Quote: quote, QuoteStart: start, QuoteEnd: start + len([]rune(quote)), Lang: lang, AsOf: date, Title: "Doc " + obj}
	}
	st := func(id, text, lang, date string, e consolidate.Evidence) consolidate.Statement {
		return consolidate.Statement{ID: id, Text: text, Lang: lang, AsOf: date, Entities: []string{"work/tower"}, Evidence: []consolidate.Evidence{e}, Basis: consolidate.CoverageClaims, OnTopic: true}
	}
	return &consolidate.KnowledgeSet{
		Query: "Fais-moi une synthèse sur la tour", Language: "fr",
		Entities: []consolidate.EntityRef{{Slug: "work/tower", Label: "Tour Eiffel", Linked: true, Objects: 2}},
		Statements: []consolidate.Statement{
			st("s_1", "The Eiffel Tower is 330 meters tall.", "en", "2022", ev("oen", "oen/claim/0", "The tower is 330 meters (1,083 ft) tall.", "en", "2022", 12)),
			st("s_2", "La tour Eiffel a été achevée en 1889.", "fr", "1889", ev("ofr", "ofr/claim/0", "La tour Eiffel a été achevée en 1889 pour l'Exposition universelle.", "fr", "1889", 40)),
			st("s_3", "The tower receives about six million visitors a year.", "en", "2019", ev("oen", "oen/claim/1", "It welcomes about six million visitors a year.", "en", "2019", 80)),
			st("s_4", "La tour est repeinte tous les sept ans.", "fr", "", ev("ofr", "ofr/claim/1", "Elle est repeinte tous les sept ans.", "fr", "", 120)),
		},
		Coverage: consolidate.Coverage{Basis: consolidate.CoverageClaims, Objects: 2, Claims: 4, Statements: 4, LinkCoverage: consolidate.LinkCoverageFull},
	}
}

func TestWriterReplaysFromACassette(t *testing.T) {
	client, calls := providertest.OllamaClient(t, "testdata/cassettes/brief-fr")
	llm := providers.NewOllamaLLMProvider("http://127.0.0.1:11435", writerModel).WithHTTPClient(client)
	set := cassetteSet()
	res, err := compose.Run(context.Background(), llm, compose.Input{
		Query: set.Query, Language: "fr", Selection: compose.Selection{Structure: compose.Brief, Basis: compose.BasisExplicit}, Set: set,
	})
	require.NoError(t, err)
	assert.LessOrEqual(t, len(calls.URLs()), 4, "the brief, its lead, the relations: one retry at most")
	require.NotEmpty(t, res.Statements, "the model wrote at least one statement")

	stored := map[string]bool{}
	for _, s := range set.Statements {
		for _, e := range s.Evidence {
			stored[e.Quote] = true
		}
	}
	for _, st := range res.Statements {
		require.NotEmpty(t, st.Evidence, "every statement has a credit: %q", st.Text)
		for _, e := range st.Evidence {
			assert.True(t, stored[e.Quote], "quote %q is stored", e.Quote)
		}
	}
	cites := citation.ParseCitations(res.Text)
	require.NotEmpty(t, cites)
	for _, c := range cites {
		assert.Subset(t, []string{"oen", "ofr"}, c.IDs)
	}
	for _, q := range []string{"> The tower is 330 meters (1,083 ft) tall.", "> La tour Eiffel a été achevée en 1889 pour l'Exposition universelle."} {
		assert.Contains(t, res.Text, q, "a quote in the language it was written in")
	}
	// The statements the model wrote are in the output language, or the
	// result says they may not be.
	var prose []string
	for _, st := range res.Statements {
		prose = append(prose, st.Text)
	}
	if got := doclang.Detect(strings.Join(prose, "\n")); got.Known() {
		assert.True(t, got.Code == "fr" || contains(res.Warnings, compose.WarnLanguageMismatch), "detected %s, warnings %v", got.Code, res.Warnings)
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
