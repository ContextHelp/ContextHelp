package compose

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// fakeGen answers each call with the next canned reply, or the function's.
type fakeGen struct {
	mu      sync.Mutex
	replies []string
	fn      func(prompt string, call int) (string, error)
	prompts []string
}

func (f *fakeGen) Generate(ctx context.Context, prompt string) (string, error) {
	f.mu.Lock()
	n := len(f.prompts)
	f.prompts = append(f.prompts, prompt)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(prompt, n)
	}
	if n >= len(f.replies) {
		return "", errors.New("no more replies")
	}
	return f.replies[n], nil
}

func (f *fakeGen) calls() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.prompts) }

// noThreads is the set without its conflict: nothing but the writer to show.
func noThreads(set *consolidate.KnowledgeSet) *consolidate.KnowledgeSet {
	set.Threads, set.Statements[0].Thread, set.Statements[1].Thread = nil, "", ""
	return set
}

func ev(obj, claim, quote, lang, date string, start int) consolidate.Evidence {
	return consolidate.Evidence{ObjectID: obj, ClaimID: claim, Quote: quote, QuoteStart: start, QuoteEnd: start + len([]rune(quote)), Lang: lang, AsOf: date, Title: "Doc " + obj}
}

func stmt(id, text, lang, date string, ents []string, evs ...consolidate.Evidence) consolidate.Statement {
	return consolidate.Statement{ID: id, Text: text, Lang: lang, AsOf: date, Entities: ents, Evidence: evs, Basis: consolidate.CoverageClaims}
}

// towerSet is a small set: three facts about a tower, one in French, and
// a conflict on the height.
func towerSet() *consolidate.KnowledgeSet {
	s1 := stmt("s_a", "La tour mesure 330 meters.", "fr", "2022", []string{"work/tower"}, ev("o1", "o1/claim/0", "La tour mesure 330 meters de haut.", "fr", "2022", 10))
	s2 := stmt("s_b", "The tower is 324 meters tall.", "en", "2010", []string{"work/tower"}, ev("o2", "o2/claim/0", "The tower is 324 meters tall.", "en", "2010", 4))
	s3 := stmt("s_c", "The tower opened in 1889.", "en", "1889", []string{"work/tower"}, ev("o2", "o2/claim/1", "The tower opened to the public in 1889.", "en", "1889", 60))
	s4 := stmt("s_d", "The tower is repainted every seven years.", "en", "", []string{"work/tower"}, ev("o3", "o3/claim/0", "It is repainted every seven years.", "en", "", 0))
	s1.Thread, s2.Thread = "t_x", "t_x"
	s1.OnTopic, s2.OnTopic = true, true
	return &consolidate.KnowledgeSet{
		Query: "tower", Language: "en",
		Entities:   []consolidate.EntityRef{{Slug: "work/tower", Label: "The Tower", Linked: true, Objects: 3}},
		Statements: []consolidate.Statement{s1, s2, s3, s4},
		Threads:    []consolidate.Thread{{ID: "t_x", Kind: consolidate.ThreadConflict, Statements: []string{"s_b", "s_a"}}},
		Coverage:   consolidate.Coverage{Basis: consolidate.CoverageClaims, Objects: 3, Claims: 4, Statements: 4, LinkCoverage: consolidate.LinkCoverageFull},
	}
}

func input(structure string, set *consolidate.KnowledgeSet, lang string) Input {
	return Input{Query: "How tall is the tower?", Language: lang, Selection: Selection{Structure: structure, Basis: BasisExplicit}, Set: set}
}

func jsonReply(rows ...[3]any) string {
	var out []map[string]any
	for _, r := range rows {
		out = append(out, map[string]any{"section": r[0], "statement": r[1], "ids": r[2]})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

var quoteRe = regexp.MustCompile(`(?m)^\s+> (.*)$`)

// Every printed quote is a stored quote, verbatim, and every credit is a
// marker of an object of the set: the model's words never become a quote.
func TestRun_QuotesAndCreditsComeFromTheSet(t *testing.T) {
	set := towerSet()
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"answer", "The tower opened in 1889, so it is well over a century old.", []int{3}},
		[3]any{"answer", "It is repainted regularly. \"INVENTED QUOTE\"", []int{4}},
	)}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	require.Len(t, res.Statements, 2)

	stored := map[string]bool{}
	for _, s := range set.Statements {
		for _, e := range s.Evidence {
			stored[e.Quote] = true
		}
	}
	quotes := quoteRe.FindAllStringSubmatch(res.Text, -1)
	require.NotEmpty(t, quotes)
	for _, q := range quotes {
		assert.True(t, stored[q[1]], "printed quote %q is not a stored quote", q[1])
	}
	assert.NotContains(t, res.Text, "> INVENTED", "the model's text is never a quote")
	for _, st := range res.Statements {
		require.NotEmpty(t, st.Evidence, "every statement has evidence: %q", st.Text)
		for _, e := range st.Evidence {
			assert.Equal(t, e.QuoteEnd-e.QuoteStart, len([]rune(e.Quote)), "offsets span the quote")
		}
	}
	cites := citation.ParseCitations(res.Text)
	require.NotEmpty(t, cites)
	assert.Empty(t, citation.ValidateCitations(cites, objectMap(set)))
	assert.Contains(t, res.Text, "[ref:o2#o2/claim/1]")
	assert.NotContains(t, res.Text, "Disagree", "no thread of a statement the writer was not given")
}

func TestRun_DropsStatementsWithoutValidIDs(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"answer", "The tower opened to the public.", []int{3}},
		[3]any{"answer", "No ids at all.", []int{}},
		[3]any{"answer", "Ids outside the list.", []int{99, 0, -1}},
	)}}
	res, err := Run(context.Background(), gen, input(Answer, towerSet(), "en"))
	require.NoError(t, err)
	require.Len(t, res.Statements, 1)
	assert.Equal(t, 2, res.Dropped)
	assert.Contains(t, res.Warnings, WarnDropped)
	assert.NotContains(t, res.Text, "No ids at all")
	assert.NotContains(t, res.Text, "outside the list")
}

func TestRun_ReplyWithNoUsableStatementIsAnError(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply([3]any{"answer", "x", []int{42}})}}
	_, err := Run(context.Background(), gen, input(Answer, noThreads(towerSet()), "en"))
	require.Error(t, err)
}

func TestRun_NoModelNoSet(t *testing.T) {
	empty := &consolidate.KnowledgeSet{Query: "q", Language: "en"}
	gen := &fakeGen{}
	res, err := Run(context.Background(), gen, input(Brief, empty, "en"))
	require.NoError(t, err)
	assert.Equal(t, 0, gen.calls())
	assert.Contains(t, res.Warnings, WarnEmptySet)
	_, err = Run(context.Background(), nil, input(Brief, towerSet(), "en"))
	assert.ErrorIs(t, err, ErrNoWriter)
}

// A contradiction prints both sides, with source, language, date and quote,
// the conflict marker, and no verdict.
func TestRun_ConflictShowsBothSidesNeverResolved(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"facts", "The height is given as 324 meters.", []int{2}},
		[3]any{"facts", "A more recent source says 330 meters.", []int{1}},
		[3]any{"facts", "It opened in 1889.", []int{3}},
	)}}
	res, err := Run(context.Background(), gen, input(Brief, towerSet(), "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Contains(t, res.Text, "## "+fs.Conflicts)
	assert.Contains(t, res.Text, fs.ConflictMarker+" "+fs.Disagree)
	assert.Contains(t, res.Text, "> La tour mesure 330 meters de haut.")
	assert.Contains(t, res.Text, "> The tower is 324 meters tall.")
	assert.Contains(t, res.Text, "  [ref:o1#o1/claim/0] Doc o1 (French, 2022)", "source, language and date of the French side, under its quote")
	assert.Contains(t, res.Text, "  [ref:o2#o2/claim/0] Doc o2 (English, 2010)")
	assert.Contains(t, res.Text, "324 meters")
	assert.Contains(t, res.Text, "330 meters")
	for _, verdict := range []string{"is correct", "is wrong", "the right", "actually"} {
		assert.NotContains(t, res.Text, verdict)
	}
	// Each side is printed once: the thread statements are not repeated in the body.
	assert.Equal(t, 1, strings.Count(res.Text, "> The tower is 324 meters tall."))
}

// Without the writer's sentence for a side, the side is still printed, as
// stored, so a model that skips one never hides it.
func TestRun_ThreadSideTheWriterSkippedPrintsItsQuotesOnly(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply([3]any{"facts", "It opened in 1889.", []int{3}})}}
	res, err := Run(context.Background(), gen, input(Brief, towerSet(), "en"))
	require.NoError(t, err)
	assert.Contains(t, res.Text, "> La tour mesure 330 meters de haut.")
	assert.Contains(t, res.Text, "> The tower is 324 meters tall.")
	assert.NotContains(t, res.Text, "- La tour mesure 330 meters.", "the stored proposition, in another language, is not the document's words")
	assert.Contains(t, res.Text, "- **2022** (Sources: 1)", "the side still has its date and its count")
}

func TestRun_UpdateThreadShowsCurrentAndEarlier(t *testing.T) {
	set := towerSet()
	set.Threads = []consolidate.Thread{{ID: "t_u", Kind: consolidate.ThreadUpdate, Statements: []string{"s_a", "s_b"}}}
	for i := range set.Statements {
		switch set.Statements[i].ID {
		case "s_a":
			set.Statements[i].Thread, set.Statements[i].Role = "t_u", consolidate.RoleCurrent
		case "s_b":
			set.Statements[i].Thread, set.Statements[i].Role = "t_u", consolidate.RoleSuperseded
		}
	}
	gen := &fakeGen{replies: []string{jsonReply([3]any{"facts", "It opened in 1889.", []int{3}})}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Contains(t, res.Text, "## "+fs.Updates)
	cur := strings.Index(res.Text, fs.Current+":")
	old := strings.Index(res.Text, fs.Earlier+":")
	require.True(t, old >= 0 && cur > old, "what it replaced, then the current state:\n%s", res.Text)
	assert.Contains(t, res.Text, fs.UpdateMarker)
}

// A body statement that cites a thread member plus another statement carries
// the conflict marker.
func TestRun_InlineConflictMarker(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply([3]any{"facts", "The tower is 324 or 330 meters and opened in 1889.", []int{1, 2, 3}})}}
	res, err := Run(context.Background(), gen, input(Brief, towerSet(), "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Contains(t, res.Text, "meters and opened in 1889. "+fs.ConflictMarker)
	assert.Contains(t, res.Text, "\n  > La tour mesure 330 meters de haut.\n  [ref:o1#o1/claim/0]", "each quote carries its own credit")
}

func TestRun_LanguageMismatchRetriesOnceThenWarns(t *testing.T) {
	english := jsonReply([3]any{"answer", "The tower opened to the public in the year 1889 and it is one of the most visited monuments that people know about in this country.", []int{3}})
	french := jsonReply([3]any{"answer", "La tour a ouvert au public en 1889 et elle est l'un des monuments les plus visités que les gens connaissent dans ce pays.", []int{3}})

	gen := &fakeGen{replies: []string{english, french}}
	res, err := Run(context.Background(), gen, input(Answer, towerSet(), "fr"))
	require.NoError(t, err)
	assert.Equal(t, 3, gen.calls(), "one retry, then the call that looks for relations")
	assert.Contains(t, gen.prompts[1], "IMPORTANT")
	assert.Contains(t, res.Text, "La tour a ouvert")
	assert.NotContains(t, res.Warnings, WarnLanguageMismatch)
	assert.Equal(t, 3, res.Calls)

	gen = &fakeGen{replies: []string{english, english, french}}
	res, err = Run(context.Background(), gen, input(Answer, towerSet(), "fr"))
	require.NoError(t, err)
	assert.Equal(t, 3, gen.calls(), "never more than one retry")
	assert.Contains(t, res.Warnings, WarnLanguageMismatch)
	assert.Contains(t, res.Text, "The tower opened", "the retry's answer ships with the warning")
}

func TestRun_LanguageMatchNeedsNoRetry(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply([3]any{"answer", "The tower opened to the public in the year 1889 and it is one of the most visited monuments that people know about in this country.", []int{3}})}}
	res, err := Run(context.Background(), gen, input(Answer, towerSet(), "en"))
	require.NoError(t, err)
	assert.Equal(t, 2, gen.calls(), "the answer, then the call that looks for relations")
	assert.Empty(t, res.Warnings)
}

func TestRun_FixedStringsFollowTheLanguage(t *testing.T) {
	for _, code := range doclang.Codes() {
		t.Run(code, func(t *testing.T) {
			gen := &fakeGen{replies: []string{jsonReply(
				[3]any{"lead", "x", []int{3}}, [3]any{"facts", "y", []int{4}},
			)}}
			res, err := Run(context.Background(), gen, input(Brief, towerSet(), code))
			require.NoError(t, err)
			fs, _ := doclang.FixedStringsFor(code)
			for _, want := range []string{"## " + fs.Overview, "## " + fs.Conflicts, "## " + fs.Sources, fs.ConflictMarker, fs.Disagree} {
				assert.Contains(t, res.Text, want)
			}
		})
	}
}

func TestRun_TimelineOrdersByDateAndPrefixesIt(t *testing.T) {
	set := towerSet()
	set.Threads, set.Statements[0].Thread, set.Statements[1].Thread = nil, "", ""
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"entries", "Now 330 meters.", []int{1}},
		[3]any{"entries", "The tower is repainted regularly.", []int{4}},
		[3]any{"entries", "Opened.", []int{3}},
		[3]any{"entries", "Measured 324 meters.", []int{2}},
	)}}
	res, err := Run(context.Background(), gen, input(Timeline, set, "en"))
	require.NoError(t, err)
	var order []string
	for _, l := range strings.Split(res.Text, "\n") {
		if strings.HasPrefix(l, "- **") || strings.HasPrefix(l, "- The tower is repa") {
			order = append(order, l[:min(len(l), 20)])
		}
	}
	require.Len(t, order, 4)
	assert.True(t, strings.HasPrefix(order[0], "- **1889**"), order)
	assert.True(t, strings.HasPrefix(order[1], "- **2010**"), order)
	assert.True(t, strings.HasPrefix(order[2], "- **2022**"), order)
	assert.True(t, strings.HasPrefix(order[3], "- The tower is repa"), "undated last: %v", order)
}

func TestRun_AnswerSectionKeepsThreeStatements(t *testing.T) {
	set := towerSet()
	set.Threads, set.Statements[0].Thread, set.Statements[1].Thread = nil, "", ""
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"answer", "one", []int{1}}, [3]any{"answer", "two", []int{2}},
		[3]any{"answer", "three", []int{3}}, [3]any{"answer", "four", []int{4}},
	)}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "- four")
}

func TestRun_FreeFormSectionsKeepTheWritersLabels(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"Upkeep", "It is repainted every seven years.", []int{4}},
		[3]any{"Opening", "It opened in 1889.", []int{3}},
	)}}
	res, err := Run(context.Background(), gen, input(Comparison, towerSet(), "en"))
	require.NoError(t, err)
	assert.Contains(t, res.Text, "### Upkeep")
	assert.Contains(t, res.Text, "### Opening")
	assert.Contains(t, res.Text, "**The Tower**:")
}

func TestRun_ConflictsStructureIsTheThreadsTheWritersDisagreementsAndOpenQuestions(t *testing.T) {
	set := towerSet()
	set.Statements = append(set.Statements, stmt("s_q", "Who paid for the repainting is not known.", "en", "", nil,
		ev("o4", "o4/claim/0", "Nobody records who paid for the repainting.", "en", "", 0)),
		stmt("s_r", "The tower opened in 1890.", "en", "1890", []string{"work/tower"}, ev("o5", "o5/claim/0", "The tower opened in 1890, says a later guide.", "en", "1890", 0)))
	set.Statements[len(set.Statements)-2].Kind = "open_question"
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		// Thread members and open questions come first, the other facts after.
		assert.Less(t, strings.Index(p, "324 meters"), strings.Index(p, "repainted every seven years"))
		return jsonReply(
			[3]any{"disagree", "The tower opened in 1889 or in 1890.", []int{4, 6}},
			[3]any{"open", "Who paid for the repainting is unknown.", []int{3}}), nil
	}}
	res, err := Run(context.Background(), gen, input(Conflicts, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Equal(t, 1, strings.Count(res.Text, "## "+fs.Conflicts), "one conflicts heading for the threads and the writer's disagreements")
	assert.Less(t, strings.Index(res.Text, "## "+fs.Conflicts), strings.Index(res.Text, "## "+fs.OpenQuestions), "the conflicts come first")
	assert.Contains(t, res.Text, "> The tower is 324 meters tall.")
	assert.Contains(t, res.Text, "The tower opened in 1889 or in 1890. "+fs.ConflictMarker)
	assert.Contains(t, res.Text, "> The tower opened to the public in 1889.")
	assert.Contains(t, res.Text, "> Nobody records who paid")
}

func TestRun_ConflictsWithNothingToShowSaysSo(t *testing.T) {
	set := towerSet()
	noThreads(set)
	gen := &fakeGen{replies: []string{"[]"}}
	_, err := Run(context.Background(), gen, input(Conflicts, set, "en"))
	require.Error(t, err, "an empty reply and no threads: nothing to print")
	gen = &fakeGen{replies: []string{jsonReply([3]any{"open", "x", []int{1}})}}
	res, err := Run(context.Background(), gen, input(Conflicts, set, "en"))
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "No conflict between the sources was found", "an open question is something to show")
}

func TestCleanStatement(t *testing.T) {
	for in, want := range map[string]string{
		"The height is 330 meters, as stated in statement [5].":            "The height is 330 meters.",
		"It was named 'tour de 300', as noted in statements [1] and [10].": "It was named 'tour de 300'.",
		"The tower opened in 1889 [3].":                                    "The tower opened in 1889.",
		"La tour mesure 330 m (selon l'énoncé [2]).":                       "La tour mesure 330 m.",
		"The tower is tall (see statement 4) and old.":                     "The tower is tall and old.",
		"Plain sentence with 3 numbers, 2024 and 330.":                     "Plain sentence with 3 numbers, 2024 and 330.",
	} {
		assert.Equal(t, want, cleanStatement(in), in)
	}
}

func TestRun_NotCheckedLine(t *testing.T) {
	set := towerSet()
	set.Coverage.LinkCoverage = consolidate.LinkCoverageNone
	gen := &fakeGen{replies: []string{jsonReply([3]any{"answer", "x", []int{3}})}}
	res, err := Run(context.Background(), gen, input(Answer, set, "fr"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("fr")
	assert.Contains(t, res.Text, fmt.Sprintf(fs.NotCheckedFor, 4))
}

func TestRun_LongQuoteIsCutAtASentence(t *testing.T) {
	long := strings.Repeat("The tower is tall and old. ", 30)
	set := &consolidate.KnowledgeSet{
		Statements: []consolidate.Statement{stmt("s_l", "Long.", "en", "", nil, ev("o9", "o9/claim/0", long, "en", "", 100))},
		Coverage:   consolidate.Coverage{LinkCoverage: consolidate.LinkCoverageFull},
	}
	gen := &fakeGen{replies: []string{jsonReply([3]any{"answer", "x", []int{1}})}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	e := res.Statements[0].Evidence[0]
	assert.LessOrEqual(t, len([]rune(e.Quote)), 301)
	assert.True(t, strings.HasPrefix(long, strings.TrimSuffix(e.Quote, "…")), "a prefix of the stored quote")
	assert.Equal(t, 100+len([]rune(strings.TrimSuffix(e.Quote, "…"))), e.QuoteEnd)
}

// bigSet is a fat topic: many statements over several entities.
func bigSet(entities, perEntity int) *consolidate.KnowledgeSet {
	set := &consolidate.KnowledgeSet{Query: "fat", Language: "en", Coverage: consolidate.Coverage{LinkCoverage: consolidate.LinkCoverageFull}}
	for e := 0; e < entities; e++ {
		slug := fmt.Sprintf("work.e%d", e)
		set.Entities = append(set.Entities, consolidate.EntityRef{Slug: slug, Label: fmt.Sprintf("Entity %d", e), Linked: e == 0})
		for i := 0; i < perEntity; i++ {
			id := fmt.Sprintf("s_%d_%d", e, i)
			obj := fmt.Sprintf("o%d_%d", e, i)
			set.Statements = append(set.Statements, stmt(id, fmt.Sprintf("Fact %d of entity %d.", i, e), "en", "", []string{slug},
				ev(obj, obj+"/claim/0", fmt.Sprintf("Fact %d of entity %d, quoted in full.", i, e), "en", "", 0)))
		}
	}
	return set
}

func TestRun_FatTopicIsWrittenByGroupsThenALead(t *testing.T) {
	set := bigSet(12, 20) // 240 statements, 12 entities
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "Write the lead") {
			return jsonReply([3]any{"lead", "The topic spans many entities.", []int{1, 2}}), nil
		}
		return jsonReply([3]any{"facts", "A fact.", []int{1}}, [3]any{"facts", "Another fact.", []int{2}}), nil
	}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	assert.True(t, res.Hierarchical)
	assert.LessOrEqual(t, gen.calls(), 10, "total calls capped at 10")
	assert.LessOrEqual(t, gen.calls(), 10, "8 groups, the lead and the relations")
	assert.Equal(t, gen.calls(), res.Calls)
	assert.Contains(t, res.Text, "The topic spans many entities.")
	assert.Positive(t, res.NotWritten, "what no call had room for is reported")
	assert.Contains(t, res.Warnings, WarnNotWritten)
	for _, p := range gen.prompts {
		assert.LessOrEqual(t, estimateTokens(p), 6000, "input tokens per call")
	}
}

func TestRun_FailedGroupIsUnavailableNotAFailedRequest(t *testing.T) {
	set := bigSet(3, 40)
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "This call covers one part only: Entity 1") {
			return "", errors.New("model down")
		}
		if strings.Contains(p, "Write the lead") {
			return jsonReply([3]any{"lead", "Lead.", []int{1}}), nil
		}
		return jsonReply([3]any{"facts", "A fact.", []int{1}}), nil
	}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Equal(t, []string{"Entity 1"}, res.Unavailable)
	assert.Contains(t, res.Text, "### Entity 1\n\n"+fs.Unavailable)
}

func TestRun_CallCapHolds(t *testing.T) {
	set := bigSet(12, 20)
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		return jsonReply([3]any{"facts", "The tower is one of the monuments that this country has had for the long time and it is not the only one of them.", []int{1}}), nil
	}}
	in := input(Brief, set, "fr") // every reply mismatches: retries try to spend more calls
	in.Limits = Limits{MaxCalls: 10}
	_, err := Run(context.Background(), gen, in)
	require.NoError(t, err)
	assert.LessOrEqual(t, gen.calls(), 10)
}

func TestRun_TimeoutBoundsACall(t *testing.T) {
	slow := genFunc(func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	in := input(Answer, noThreads(towerSet()), "en")
	in.Limits = Limits{CallTimeout: 50 * time.Millisecond}
	start := time.Now()
	_, err := Run(context.Background(), slow, in)
	require.Error(t, err)
	assert.Less(t, time.Since(start), 5*time.Second)
}

type genFunc func(ctx context.Context, prompt string) (string, error)

func (f genFunc) Generate(ctx context.Context, p string) (string, error) { return f(ctx, p) }

func TestDescribe_PlansWithoutACall(t *testing.T) {
	p := Describe(input(Brief, bigSet(12, 20), "en"))
	assert.True(t, p.Hierarchical)
	assert.Equal(t, 9, p.Calls, "8 groups and the lead")
	assert.Len(t, p.Groups, 8)
	assert.Positive(t, p.InputTokens)
	flat := Describe(input(Answer, towerSet(), "en"))
	assert.False(t, flat.Hierarchical)
	assert.Equal(t, 1, flat.Calls)
	assert.Equal(t, 4, flat.Statements)
}

func TestParseReply(t *testing.T) {
	cases := map[string]struct {
		in   string
		want int
		nums []int
	}{
		"plain":       {`[{"section":"a","statement":"x","ids":[1,2]}]`, 1, []int{1, 2}},
		"fenced":      {"```json\n[{\"section\":\"a\",\"statement\":\"x\",\"ids\":[3]}]\n```", 1, []int{3}},
		"wrapped":     {`{"statements":[{"section":"a","statement":"x","ids":[4]}]}`, 1, []int{4}},
		"string ids":  {`[{"section":"a","statement":"x","ids":["S5","6"]}]`, 1, []int{5, 6}},
		"single id":   {`[{"section":"a","statement":"x","ids":7}]`, 1, []int{7}},
		"truncated":   {`[{"section":"a","statement":"x","ids":[1]},{"section":"a","statement":"y","ids":[2`, 1, []int{1}},
		"prose first": {"Here you go:\n[{\"section\":\"a\",\"statement\":\"x\",\"ids\":[8]}]", 1, []int{8}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := parseReply(c.in)
			require.NoError(t, err)
			require.Len(t, got, c.want)
			assert.Equal(t, c.nums, got[0].Nums)
		})
	}
	_, err := parseReply("not json at all")
	assert.Error(t, err)
	_, err = parseReply(`[{"section":"a","statement":"  ","ids":[1]}]`)
	assert.Error(t, err)
}

func TestWriterPrompt_AsksForJSONAndNeverForQuotes(t *testing.T) {
	spec, _ := SpecOf(Brief)
	p := writerPrompt(promptInput{Query: "q", Language: "fr", Spec: spec, Sections: spec.Sections,
		Items:    []item{{n: 1, stmt: consolidate.Statement{Text: "The tower opened.", Lang: "en", AsOf: "1889"}}},
		Glossary: map[string]string{"work/tower": "La Tour"}, Max: 5, Disagree: "Sources disagree", Updated: "[updated]"})
	assert.Contains(t, p, "French")
	assert.Contains(t, p, "[1] (en, 1889) The tower opened.")
	assert.Contains(t, p, "La Tour")
	assert.Contains(t, p, `"ids"`)
	assert.Contains(t, p, "Do not quote")
	assert.Contains(t, p, "never say which one is right")
	assert.Contains(t, p, `begins with "Sources disagree:"`, "the writer opens a disagreement with the document's own words")
	assert.Contains(t, p, `begins with "[updated]"`)
}

// A structure that reads the best statements only never goes hierarchical,
// and shows the threads of those statements only.
func TestRun_AnswerReadsTheBestStatementsAndTheirThreadsOnly(t *testing.T) {
	set := bigSet(4, 40) // 160 statements about four entities
	set.Statements[150].Thread = "t_far"
	set.Statements[151].Thread = "t_far"
	set.Threads = []consolidate.Thread{{ID: "t_far", Kind: consolidate.ThreadConflict, Statements: []string{set.Statements[150].ID, set.Statements[151].ID}}}
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		return jsonReply([3]any{"answer", "A fact.", []int{1}}), nil
	}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	assert.False(t, res.Hierarchical)
	assert.Equal(t, 2, gen.calls(), "the answer and the relations")
	assert.Zero(t, res.NotWritten, "reading the best is the design, not a loss")
	assert.Empty(t, res.Threads, "the conflict among statements the writer never saw is not in the document")
	assert.NotContains(t, res.Text, "## Conflicts")
	assert.LessOrEqual(t, strings.Count(gen.prompts[0], "\n["), 60+1)
}

// A writer that answers nothing usable does not fail a document whose
// threads print from stored data: both sides still show, and the rest says
// it is unavailable.
func TestRun_FlatFailureWithThreadsStillShowsThem(t *testing.T) {
	gen := &fakeGen{replies: []string{"I cannot do that."}}
	res, err := Run(context.Background(), gen, input(Conflicts, towerSet(), "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Contains(t, res.Text, "> The tower is 324 meters tall.")
	assert.Contains(t, res.Text, "> La tour mesure 330 meters de haut.")
	assert.Contains(t, res.Text, "### "+fs.OpenQuestions+"\n\n"+fs.Unavailable)
	assert.Equal(t, []string{fs.OpenQuestions}, res.Unavailable)
	require.Len(t, res.Failures, 1)

	set := towerSet()
	set.Threads, set.Statements[0].Thread, set.Statements[1].Thread = nil, "", ""
	_, err = Run(context.Background(), &fakeGen{replies: []string{"I cannot do that."}}, input(Answer, set, "en"))
	require.Error(t, err, "nothing to show without the writer")
}

func TestOnTopicFirst_ReadsTheTopicFirstAndDropsNothing(t *testing.T) {
	sts := []consolidate.Statement{{ID: "far1"}, {ID: "on1", OnTopic: true}, {ID: "far2"}, {ID: "inThread", Thread: "t1"}, {ID: "on2", OnTopic: true, Thread: "t1"}}
	var ids []string
	for _, s := range onTopicFirst(sts) {
		ids = append(ids, s.ID)
	}
	assert.Equal(t, []string{"on1", "inThread", "on2", "far1", "far2"}, ids,
		"the topic first in the set's order, with the member of its thread; the neighbours after; none dropped")
}

func TestRun_AStatementCitesAtMostFourStatements(t *testing.T) {
	set := bigSet(1, 10)
	gen := &fakeGen{replies: []string{jsonReply([3]any{"facts", "Fact of the entity.", []int{1, 2, 3, 4, 5, 6, 7}})}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	require.Len(t, res.Statements, 1)
	assert.Len(t, res.Statements[0].IDs, 4)
}

func TestRun_FoldedPassagesAreTheUnwrittenOnesAsTheyAre(t *testing.T) {
	set := noThreads(towerSet())
	q := "The tower is 324 meters tall, say the surveyors."
	set.Statements[1].Evidence[0].Quote, set.Statements[1].Evidence[0].QuoteEnd = q, set.Statements[1].Evidence[0].QuoteStart+len([]rune(q))
	gen := &fakeGen{replies: []string{jsonReply([3]any{"facts", "The tower opened in 1889.", []int{3}})}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	require.Contains(t, res.Text, "## "+fs.AlsoIn)
	_, more, _ := strings.Cut(res.Text, "## "+fs.AlsoIn)
	assert.Contains(t, more, "> La tour mesure 330 meters de haut.\n  [ref:o1#o1/claim/0] Doc o1 (French, 2022)")
	assert.Contains(t, more, "> "+q)
	assert.Contains(t, more, "> It is repainted every seven years.")
	assert.NotContains(t, more, "opened to the public", "what the writer stated is not repeated")
	assert.Less(t, strings.Index(more, "324 meters"), strings.Index(more, "repainted"), "passages with a figure come first")
	assert.Len(t, res.Further, 3)
	for _, e := range res.Further {
		assert.Equal(t, e.QuoteEnd-e.QuoteStart, len([]rune(strings.TrimSuffix(e.Quote, "…"))))
	}

	// An answer folds two, a brief what the writer left, up to sixty; the conflicts structure none.
	big := bigSet(1, 20)
	res, err = Run(context.Background(), &fakeGen{replies: []string{jsonReply([3]any{"answer", "A fact.", []int{1}})}}, input(Answer, big, "en"))
	require.NoError(t, err)
	assert.Len(t, res.Further, 2)
	res, err = Run(context.Background(), &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "Write the lead") {
			return jsonReply([3]any{"lead", "A lead.", []int{1}}), nil
		}
		return jsonReply([3]any{"facts", "Fact 0 of entity 0.", []int{1}}), nil
	}}, input(Brief, big, "en"))
	require.NoError(t, err)
	assert.Len(t, res.Further, 19)
	res, err = Run(context.Background(), &fakeGen{replies: []string{jsonReply([3]any{"open", "x", []int{1}})}}, input(Conflicts, noThreads(towerSet()), "en"))
	require.NoError(t, err)
	assert.Empty(t, res.Further)
}

func TestFiguresAgree(t *testing.T) {
	cited := consolidate.Statement{Text: "La tour mesure 330 m.", Evidence: []consolidate.Evidence{{Quote: "La tour mesure 1 083 pieds."}}}
	assert.True(t, figuresAgree("The tower is 330 meters tall.", cited), "a shared figure")
	assert.True(t, figuresAgree("The tower is 1,083 feet.", cited), "separators do not matter")
	assert.False(t, figuresAgree("The tower opened in 1889.", cited), "a figure the cited statement does not hold")
	assert.True(t, figuresAgree("The tower is tall.", cited), "no figure in the sentence: nothing to disagree")
	assert.True(t, figuresAgree("It opened in 1889.", consolidate.Statement{Text: "It opened."}), "no figure in the statement")
}

func TestRun_AnIdWhoseFiguresDisagreeIsDropped(t *testing.T) {
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"facts", "The tower opened in 1889.", []int{3, 1}}, // 1 holds 330 and 2022
		[3]any{"facts", "A claim with only a wrong figure: 1200.", []int{2}},
	)}}
	res, err := Run(context.Background(), gen, input(Brief, noThreads(towerSet()), "en"))
	require.NoError(t, err)
	require.Len(t, res.Statements, 1)
	assert.Equal(t, []string{"s_c"}, res.Statements[0].IDs)
	assert.Equal(t, 1, res.Dropped)
}

// A claim that quotes a clause is printed as the sentence that holds it:
// verbatim, at the sentence's offsets.
func TestRun_ClauseQuoteIsPrintedAsItsSentence(t *testing.T) {
	e := ev("o9", "o9/claim/0", "completed in 2004", "en", "2004", 30)
	e.Context, e.ContextStart, e.ContextEnd = "The viaduct is a cable-stayed bridge completed in 2004 near Millau.", 5, 71
	set := &consolidate.KnowledgeSet{
		Statements: []consolidate.Statement{stmt("s_c", "Completed in 2004.", "en", "2004", nil, e)},
		Coverage:   consolidate.Coverage{LinkCoverage: consolidate.LinkCoverageFull},
	}
	gen := &fakeGen{replies: []string{jsonReply([3]any{"answer", "The viaduct was completed in 2004.", []int{1}})}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	assert.Contains(t, res.Text, "> The viaduct is a cable-stayed bridge completed in 2004 near Millau.")
	got := res.Statements[0].Evidence[0]
	assert.Equal(t, 5, got.QuoteStart)
	assert.Equal(t, 71, got.QuoteEnd)
	assert.Empty(t, got.Context)
}

func TestWordsAgree(t *testing.T) {
	en := consolidate.Statement{Lang: "en", Text: "The Millau Viaduct is part of the A75 autoroute from Paris to Béziers."}
	assert.False(t, wordsAgree("Mont-Saint-Michel is a UNESCO World Heritage Site.", en, "en"), "a statement about another thing")
	assert.True(t, wordsAgree("The viaduct belongs to the A75 autoroute.", en, "en"), "a name or a content word in common")
	assert.True(t, wordsAgree("Millau possède un viaduc.", consolidate.Statement{Lang: "fr", Text: "Le viaduc de Millau fait partie de l'A75."}, "en"),
		"another language: not compared")
	assert.True(t, wordsAgree("It is.", en, "en"), "nothing to compare")
	assert.True(t, wordsAgree("Il est là.", consolidate.Statement{Lang: "en", Text: "x"}, "en"))
}

// A panic while one group is written is that group's failure.
func TestRun_APanicInAGroupIsThatGroupsFailure(t *testing.T) {
	set := bigSet(3, 40)
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "This call covers one part only: Entity 1") {
			panic("boom")
		}
		if strings.Contains(p, "Write the lead") {
			return jsonReply([3]any{"lead", "Fact lead.", []int{1}}), nil
		}
		return jsonReply([3]any{"facts", "Fact of entity.", []int{1}}), nil
	}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	assert.Equal(t, []string{"Entity 1"}, res.Unavailable)
	require.NotEmpty(t, res.Failures)
	assert.Contains(t, res.Failures[0], "boom")
}

func TestCleanStatement_SourceNumbers(t *testing.T) {
	for in, want := range map[string]string{
		"The budget rose to 5.1 million euros as stated in source 12.":                                          "The budget rose to 5.1 million euros.",
		"The tower was 312 meters tall (32), and later 330 meters (9).":                                         "The tower was 312 meters tall, and later 330 meters.",
		"It opened in June 2026, as noted in source 4 and confirmed in source 8.":                               "It opened in June 2026.",
		"The tower is 330 meters tall, while the viaduct is 343 meters; statements [5] and [12] describe this.": "The tower is 330 meters tall, while the viaduct is 343 meters.",
		"A 1,083 ft (330 m) tower and 2,460 meters of deck.":                                                    "A 1,083 ft (330 m) tower and 2,460 meters of deck.",
	} {
		assert.Equal(t, want, cleanStatement(in), in)
	}
}
