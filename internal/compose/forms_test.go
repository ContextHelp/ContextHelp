package compose

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// A timeline is ordered by the dates its passages state, not by the date of
// the source: an entry with a year-only source date but a full date in its
// quote sits at the full date, and what no date can be read for comes last
// under its own heading.
func TestRun_TimelineReadsDatesFromThePassages(t *testing.T) {
	set := &consolidate.KnowledgeSet{Query: "chantier", Language: "en", Coverage: consolidate.Coverage{LinkCoverage: consolidate.LinkCoverageFull},
		Statements: []consolidate.Statement{
			stmt("s1", "The work began on 6 May 2025.", "en", "2025", nil, ev("o1", "o1/claim/0", "The work began on 6 May 2025 at the north bank.", "en", "2025", 0)),
			stmt("s2", "The council voted the budget on 10 March 2025.", "en", "2025", nil, ev("o1", "o1/claim/1", "The council voted the budget on 10 March 2025.", "en", "2025", 60)),
			stmt("s3", "Completion moves from March 2026 to June 2026.", "en", "2025-09-02", nil, ev("o2", "o2/claim/0", "Completion moves from March 2026 to June 2026.", "en", "2025-09-02", 0)),
			stmt("s4", "The footbridge is 86 meters long.", "en", "", nil, ev("o3", "o3/claim/0", "The footbridge will measure 86 meters in length.", "en", "", 0)),
		},
	}
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"entries", "Completion was postponed from March to June 2026.", []int{3}},
		[3]any{"entries", "The footbridge is 86 meters long.", []int{4}},
		[3]any{"entries", "Work began on 6 May 2025.", []int{1}},
		[3]any{"entries", "The council voted the budget on 10 March 2025.", []int{2}},
	)}}
	res, err := Run(context.Background(), gen, input(Timeline, set, "en"))
	require.NoError(t, err)
	var order []string
	for _, l := range strings.Split(res.Text, "\n") {
		if strings.HasPrefix(l, "- **") || strings.HasPrefix(l, "- The footbridge") {
			order = append(order, l[:min(len(l), 16)])
		}
	}
	assert.Equal(t, []string{"- **2025-03-10**", "- **2025-05-06**", "- **2025-09-02**", "- The footbridge"}, order,
		"the date of the event, a plan is placed at the date of the note that made it, undated last")
	fs, _ := doclang.FixedStringsFor("en")
	assert.Contains(t, res.Text, "### "+fs.Undated)
	assert.Less(t, strings.Index(res.Text, "2025-09-02"), strings.Index(res.Text, "### "+fs.Undated))
}

// A comparison lists every subject under every aspect in the same order, and
// says so when the sources hold nothing for one; what differs is written
// from the aspect's statements in a call of its own.
func TestRun_ComparisonAlignsSubjectsAndAsksWhatDiffers(t *testing.T) {
	s1 := stmt("s1", "The tower is 330 meters tall.", "en", "", []string{"work/tower"}, ev("o1", "o1/claim/0", "The tower is 330 meters tall, say the surveyors.", "en", "", 0))
	s2 := stmt("s2", "The viaduct is 343 meters tall.", "en", "", []string{"work/viaduct"}, ev("o2", "o2/claim/0", "The viaduct is 343 meters tall, say the engineers.", "en", "", 0))
	s3 := stmt("s3", "The tower opened in 1889.", "en", "1889", []string{"work/tower"}, ev("o1", "o1/claim/1", "The tower opened to the public in 1889.", "en", "1889", 60))
	set := &consolidate.KnowledgeSet{Query: "tower versus viaduct", Language: "en", Coverage: consolidate.Coverage{LinkCoverage: consolidate.LinkCoverageFull},
		Entities:   []consolidate.EntityRef{{Slug: "work/tower", Label: "Tower", Linked: true}, {Slug: "work/viaduct", Label: "Viaduct", Linked: true}},
		Statements: []consolidate.Statement{s1, s2, s3}}
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "This call covers one part only: Height") {
			return jsonReply([3]any{"differs", "The viaduct is 13 meters taller than the tower.", []int{1, 2}}), nil
		}
		return jsonReply(
			[3]any{"Height", "The Tower is 330 meters tall.", []int{1}},
			[3]any{"Height", "The Viaduct is 343 meters tall.", []int{2}},
			[3]any{"Opening", "The Tower opened in 1889.", []int{3}},
		), nil
	}}
	res, err := Run(context.Background(), gen, input(Comparison, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Contains(t, res.Text, "### Height")
	assert.Contains(t, res.Text, "### Opening")
	assert.Less(t, strings.Index(res.Text, "- **Tower**: The Tower is 330"), strings.Index(res.Text, "- **Viaduct**: The Viaduct is 343"), "subjects in the same order")
	assert.Contains(t, res.Text, "- **Viaduct**: "+fs.NoStatement, "a subject without a statement says so")
	assert.Contains(t, res.Text, "## "+fs.Differs+"\n\n- The viaduct is 13 meters taller than the tower.")
	assert.Less(t, strings.Index(res.Text, "### Opening"), strings.Index(res.Text, "## "+fs.Differs), "what differs comes last")
	assert.Equal(t, 3, gen.calls(), "the aspects, what differs of the aspect that has two subjects, the relations")
}

// A change prints what it replaced first, then the current state, under one
// heading, whether the writer stated it or not.
func TestRun_ChangesPrintWasThenNowUnderOneHeading(t *testing.T) {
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
	gen := &fakeGen{replies: []string{jsonReply([3]any{"changes", "The height went from 324 to 330 meters.", []int{2, 1}})}}
	res, err := Run(context.Background(), gen, input(Changes, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Equal(t, 1, strings.Count(res.Text, "## "+fs.Changes), "one heading:\n%s", res.Text)
	was, now := strings.Index(res.Text, fs.Earlier+":"), strings.Index(res.Text, fs.Current+":")
	require.True(t, was >= 0 && now > was, res.Text)
	assert.Contains(t, res.Text, fs.UpdateMarker)
	assert.Contains(t, res.Text, "The height went from 324 to 330 meters.")
	assert.Contains(t, res.Text, fs.Earlier+": "+"Doc o2", "the written change labels its quotes by their role in the thread")
}

// An answer is the answer first, then its evidence: more sentences than the
// answer holds spill into the evidence, and a thread the answer does not
// state no part of is not printed.
func TestRun_AnswerSpillsIntoEvidenceAndCarriesCitedThreadsOnly(t *testing.T) {
	set := towerSet()
	set.Statements = append(set.Statements, stmt("s_e", "The tower stands on the Champ de Mars.", "en", "", []string{"work/tower"}, ev("o4", "o4/claim/0", "The tower stands on the Champ de Mars in Paris.", "en", "", 0)))
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"answer", "The tower opened in 1889 to the public.", []int{3}},
		[3]any{"answer", "It is repainted every seven years by workers.", []int{4}},
		[3]any{"answer", "It stands on the Champ de Mars in the city.", []int{5}},
	)}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	ans, sup := strings.Index(res.Text, "## "+fs.Answer), strings.Index(res.Text, "## "+fs.Support)
	require.True(t, ans >= 0 && sup > ans, res.Text)
	assert.Less(t, sup, strings.Index(res.Text, "It stands on the Champ de Mars"), "the third sentence is in the evidence")
	assert.Less(t, strings.Index(res.Text, "It is repainted every seven years"), sup, "the second is still the answer")
	assert.NotContains(t, res.Text, fs.Disagree, "the thread about the height is not about what the answer states")
	assert.Empty(t, res.Threads)
}

// A statement that only repeats quotes already on the page is not printed
// again.
func TestRun_NothingIsSaidTwice(t *testing.T) {
	set := noThreads(towerSet())
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"facts", "The tower opened in 1889.", []int{3}},
		[3]any{"facts", "Its opening was in the year 1889 itself.", []int{3}},
		[3]any{"facts", "The paint is renewed every seven years.", []int{4}},
	), jsonReply([3]any{"lead", "The tower dates from 1889 and is repainted.", []int{1, 2}})}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(res.Text, "> The tower opened to the public in 1889."), "once for the fact, once for the lead that credits itself; not for the repeat")
	assert.NotContains(t, res.Text, "Its opening was in the year")
	assert.Len(t, res.Statements, 3, "the lead and the two facts") // lead from its own call
}

// A small model's claim links find few disagreements, so the writer is asked
// which statements it reads disagree or replace one another; what it finds
// prints with the stored threads, with both sides quoted, and is kept only
// when each side holds a figure the other lacks.
func TestRun_RelationsTheWriterFindsPrintUnderTheConflictsHeading(t *testing.T) {
	set := noThreads(towerSet())
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "Reply with [] when none disagree") {
			return jsonReply(
				[3]any{"disagree", "Sources disagree: the tower is 330 meters tall or 324 meters tall.", []int{1, 2}},
				[3]any{"disagree", "Sources disagree: the tower opened in 1889 and is repainted.", []int{3, 4}},
			), nil
		}
		return jsonReply([3]any{"answer", "The tower opened in 1889 to the public.", []int{3}}), nil
	}}
	res, err := Run(context.Background(), gen, input(Answer, set, "en"))
	require.NoError(t, err)
	fs, _ := doclang.FixedStringsFor("en")
	assert.Equal(t, 1, strings.Count(res.Text, "## "+fs.Conflicts))
	assert.Contains(t, res.Text, "Sources disagree: the tower is 330 meters tall or 324 meters tall. "+fs.ConflictMarker)
	assert.Contains(t, res.Text, "> La tour mesure 330 meters de haut.")
	assert.Contains(t, res.Text, "> The tower is 324 meters tall.")
	assert.NotContains(t, res.Text, "is repainted.", "a pair with no figure to differ is a guess, not a relation")

	// No relation to find: the writer answers [], and the document is the answer alone.
	gen = &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "Reply with [] when none disagree") {
			return "[]", nil
		}
		return jsonReply([3]any{"answer", "The tower opened in 1889 to the public.", []int{3}}), nil
	}}
	res, err = Run(context.Background(), gen, input(Answer, noThreads(towerSet()), "en"))
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "## "+fs.Conflicts)
	assert.Empty(t, res.Failures)
}

// A brief is for reading: more aspects, or more statements under one, than
// its bounds allow are left out, and the result says how many.
func TestRun_TheBoundsOfASectionAreCountedNotSilent(t *testing.T) {
	saved := specs[Brief]
	defer func() { specs[Brief] = saved }()
	narrow := saved
	narrow.Sections = append([]SectionSpec(nil), saved.Sections...)
	narrow.Sections[1].Labels, narrow.Sections[1].PerLabel = 3, 2
	specs[Brief] = narrow
	facets := narrow.Sections[1]
	aspects, per := facets.Labels+2, facets.PerLabel+1
	set := bigSet(1, aspects*per)
	var rows [][3]any
	for a := 0; a < aspects; a++ {
		for k := 0; k < per; k++ {
			i := a*per + k
			rows = append(rows, [3]any{fmt.Sprintf("Aspect %d", a+1), fmt.Sprintf("Fact %d of entity 0 concerns the %s.", i, wordFor(i)), []int{i + 1}})
		}
	}
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "Write the lead") {
			return jsonReply([3]any{"lead", "The entity has many facts.", []int{1, 2}}), nil
		}
		return jsonReply(rows...), nil
	}}
	res, err := Run(context.Background(), gen, input(Brief, set, "en"))
	require.NoError(t, err)
	sub := regexp.MustCompile(`(?m)^## Aspect \d+$`).FindAllString(res.Text, -1)
	assert.Len(t, sub, facets.Labels, "no more aspects than the bound")
	assert.Equal(t, aspects*per-facets.Labels*facets.PerLabel, res.Trimmed, "what the bounds left out is counted")
	assert.Contains(t, res.Warnings, WarnTrimmed)
	for _, sec := range strings.Split(res.Text, "\n## ")[1:] {
		if strings.HasPrefix(sec, "Aspect") {
			assert.LessOrEqual(t, strings.Count(sec, "concerns the"), facets.PerLabel, "no more statements under an aspect than the bound")
		}
	}
}

// wordFor is a distinct word for each n, so that no two statements read alike.
func wordFor(n int) string {
	letters := "bcdfghjklmnpqrstvwxz"
	return string(letters[n%len(letters)]) + string(letters[(n/len(letters))%len(letters)]) + "ound" + string(letters[(n*7)%len(letters)]) + "ation"
}

// A document is about what the question names: written statements whose
// sources are all about something else are left out (and counted), when the
// set holds enough that are about it.
func TestRun_StatementsAboutSomethingElseAreLeftOut(t *testing.T) {
	set := towerSet()
	set.Statements = append(set.Statements, stmt("s_g", "The Games were held in Paris.", "en", "2024", []string{"event/games"}, ev("o9", "o9/claim/0", "The Games were held in Paris in 2024 over two weeks.", "en", "2024", 0)))
	set.Statements[2].OnTopic, set.Statements[3].OnTopic = true, true
	gen := &fakeGen{fn: func(p string, _ int) (string, error) {
		if strings.Contains(p, "Write the lead") {
			return jsonReply([3]any{"lead", "The tower opened in 1889.", []int{1}}), nil
		}
		return jsonReply(
			[3]any{"History", "The tower opened in 1889 to the public.", []int{3}},
			[3]any{"Games", "The Games were held in Paris in 2024.", []int{5}},
		), nil
	}}
	res, err := Run(context.Background(), gen, input(Brief, noThreads(set), "en"))
	require.NoError(t, err)
	assert.NotContains(t, res.Text, "The Games were held in Paris in 2024.")
	assert.Equal(t, 1, res.Trimmed)
	assert.Contains(t, res.Warnings, WarnTrimmed)
}

// What changed keeps the statements that state a change and leaves out the
// facts that did not change.
func TestRun_ChangesLeaveOutWhatDidNotChange(t *testing.T) {
	set := noThreads(towerSet())
	gen := &fakeGen{replies: []string{jsonReply(
		[3]any{"changes", "The height went from 324 to 330 meters.", []int{2, 1}},
		[3]any{"changes", "The tower is repainted every seven years.", []int{4}},
	)}}
	res, err := Run(context.Background(), gen, input(Changes, set, "en"))
	require.NoError(t, err)
	assert.Contains(t, res.Text, "The height went from 324 to 330 meters.")
	assert.NotContains(t, res.Text, "repainted every seven years.\n")
	assert.Equal(t, 1, res.Trimmed)
}

// Two entities that are one thing under two names are one subject.
func TestSubjectSlugs_AnAliasIsNotASecondSubject(t *testing.T) {
	set := &consolidate.KnowledgeSet{Entities: []consolidate.EntityRef{
		{Slug: "place/notre-dame", Label: "La cathédrale Notre-Dame de Paris", Linked: true},
		{Slug: "work/notre-dame", Label: "Notre-Dame de Paris", Linked: true},
		{Slug: "place/louvre", Label: "Louvre", Linked: true},
		{Slug: "event/paris-2024", Label: "Paris 2024 Olympics", Linked: true},
		{Slug: "event/paris-2024-para", Label: "Paris 2024 Paralympics", Linked: true},
	}}
	assert.Equal(t, []string{"place/notre-dame", "place/louvre", "event/paris-2024", "event/paris-2024-para"}, subjectSlugs(set))
}
