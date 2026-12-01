package consolidation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormUnifiesNumberAndTextForms(t *testing.T) {
	for _, tc := range [][2]string{
		{"1 436 354", "1,436,354"},
		{"1 436 354", "1436354"},
		{"6,91 millions", "6.91 millions"},
		{"Château-Saint-Michel", "chateau saint michel"},
		{"L’œuvre", "l'oeuvre"},
		{"5,889,000 visitors", "5889000 visitors"},
	} {
		if a, b := Norm(tc[0]), Norm(tc[1]); a != b {
			t.Errorf("Norm(%q)=%q, Norm(%q)=%q", tc[0], a, tc[1], b)
		}
	}
}

func TestHasAnchorMatchesWholeTokens(t *testing.T) {
	text := Norm("It received 9.0 million visitors in 2025, in a hall of 1330 m and 330 m high; 14 meters of tide.")
	for _, tc := range []struct {
		anchor string
		want   bool
	}{
		{"330", true},
		{"133", false}, // inside 1330
		{"9", false},   // inside 9.0
		{"9.0", true},
		{"2025", true},
		{"14 meters|14 m", true},
		{"huit|eight|8", false},
		{"visitors", true},
		{"", false},
	} {
		if got := HasAnchor(text, tc.anchor); got != tc.want {
			t.Errorf("HasAnchor(%q) = %v, want %v", tc.anchor, got, tc.want)
		}
	}
	if !HasAnchors(text, []string{"2025", "9.0"}) || HasAnchors(text, []string{"2025", "1999"}) || HasAnchors(text, nil) {
		t.Error("HasAnchors must need every anchor and at least one")
	}
}

func TestSentenceFindsTheAnchorSentence(t *testing.T) {
	body := "Premier fait. Le viaduc coûte 320 millions d'euros et dure 78 ans.\nAutre ligne 2004."
	if got := Sentence(body, []string{"320 millions", "78"}); got != "Le viaduc coûte 320 millions d'euros et dure 78 ans." {
		t.Errorf("Sentence = %q", got)
	}
	if Sentence(body, []string{"320 millions", "2004"}) != "" {
		t.Error("anchors in different sentences must not match")
	}
}

func TestExcerptDropsHeadingsAndCutsOnLines(t *testing.T) {
	in := "Intro sentence that is long enough to count as prose here.\nHistory\nSecond paragraph of text that goes on for a while and then some more words.\nThird paragraph that is cut off."
	got := Excerpt(in, 120)
	if strings.Contains(got, "History") || strings.Contains(got, "Third") {
		t.Errorf("Excerpt = %q", got)
	}
}

// fixture is two documents, one per language, with a conflicting figure.
func fixture() (*Fixtures, map[string]string) {
	f := &Fixtures{
		Docs: []Doc{
			{ID: "a-en", Lang: "en", Title: "Bridge", Source: SourceWikipedia, Topic: "a", MaxChars: 100},
			{ID: "a-fr", Lang: "fr", Title: "Pont", Source: SourceWikipedia, Topic: "a", MaxChars: 100},
			{ID: "b-en", Lang: "en", Title: "Tower", Source: SourceHandwritten, Topic: "b", Text: "x"},
		},
		Topics: []Topic{
			{ID: "a", Labels: map[string]string{"en": "Bridge", "fr": "Pont"}, ScopeTags: map[string][]string{"en": {"bridge"}, "fr": {"pont"}},
				Docs: []string{"a-en", "a-fr"},
				Items: []Item{
					{ID: "i-en", Doc: "a-en", Claim: "cost 394 million", Anchors: []string{"394"}},
					{ID: "i-fr", Doc: "a-fr", Claim: "cost 320 million", Anchors: []string{"320 millions|320 million"}},
				},
				Relations: []Relation{{ID: "r1", Type: RelContradicts, A: "i-en", B: "i-fr"}}},
			{ID: "b", Labels: map[string]string{"en": "Tower", "fr": "Tour"}, ScopeTags: map[string][]string{"en": {"tower"}, "fr": {"tour"}},
				Docs: []string{"b-en"}, Items: []Item{{ID: "j", Doc: "b-en", Claim: "x", Anchors: []string{"x"}}}},
		},
		Requests: []Request{{ID: "q1", Topics: []string{"a"}, Intent: IntentOpen, Lang: "en", Text: "cost?", Items: []string{"i-en", "i-fr"}, Relations: []string{"r1"}}},
	}
	f.index()
	text := map[string]string{
		"a-en": "The viaduct is a cable-stayed bridge across the Tarn valley in southern France. The cost of construction was approximately 394 million euros for the whole project.",
		"a-fr": "Le viaduc est un pont à haubans qui franchit la vallée du Tarn dans le sud de la France. D'un coût de 320 millions d'euros, il a été financé par une concession.",
		"b-en": "x marks the tower, a tall building in the middle of a large city with many visitors.",
	}
	return f, text
}

func TestScoreRequestConsolidatedResponse(t *testing.T) {
	f, text := fixture()
	ix := NewIndex(f.Docs, text, nil)
	good := `The sources disagree on the construction cost of the viaduct. The English article says: "The cost of construction was approximately 394 million euros for the whole project." (Bridge)

The French article gives another figure: "D'un coût de 320 millions d'euros, il a été financé par une concession." (Pont) These two figures conflict, and the difference is not explained by either source.`
	s := f.ScoreRequest(ix, f.Requests[0], Response{Surface: "x", Text: good})
	if s.Recall != 1 || s.RecallEN.N != 1 || s.RecallFR.N != 1 {
		t.Errorf("recall = %v en %v fr %v", s.Recall, s.RecallEN, s.RecallFR)
	}
	if s.Precision != 1 {
		t.Errorf("precision = %v, cited %v", s.Precision, s.CitedDocs)
	}
	if len(s.Relations) != 1 || !s.Relations[0].Surfaced {
		t.Errorf("relation = %+v", s.Relations)
	}
	if s.Statements != 2 || s.Credited != 2 || s.CreditRate != 1 {
		t.Errorf("statements %d credited %d", s.Statements, s.Credited)
	}
	if s.ItemCredit != 1 {
		t.Errorf("item credit = %v", s.ItemCredit)
	}
	uncited := strings.ReplaceAll(strings.ReplaceAll(good, "(Bridge)", ""), "(Pont)", "")
	if u := f.ScoreRequest(ix, f.Requests[0], Response{Text: uncited}); u.Credited != 0 || u.ItemCredit != 0 {
		t.Errorf("quotes that name no document earn no credit: %+v", u)
	}
}

func TestScoreRequestRawDumpIsNotAnAnswer(t *testing.T) {
	f, text := fixture()
	ix := NewIndex(f.Docs, text, nil)
	dump := "[1] " + text["a-en"] + "\n\n[2] " + text["a-fr"] + "\n\n[3] " + text["b-en"]
	s := f.ScoreRequest(ix, f.Requests[0], Response{Surface: "find", Text: dump})
	if s.Recall != 1 {
		t.Errorf("a dump holds both values: recall = %v", s.Recall)
	}
	if s.Relations[0].Surfaced {
		t.Error("a dump must not count as flagging a contradiction")
	}
	if s.Statements != 0 || s.CreditRate != -1 || s.AuthorLang != "" || s.AuthoredN != 0 {
		t.Errorf("a dump has no authored statements: %+v", s)
	}
	if s.Precision >= 1 || s.Precision <= 0 {
		t.Errorf("one of three cited documents is off topic: precision = %v", s.Precision)
	}
}

func TestAttributionByReferenceMarker(t *testing.T) {
	f, text := fixture()
	ix := NewIndex(f.Docs, text, nil)
	ix.ObjToDoc["obj-1"] = "a-en"
	resp := "The cost of the bridge is stated at the following level in the article, as quoted here. " + text["a-en"] + " [ref:obj-1]"
	a := ix.Analyze(resp)
	if a.Statements != 1 || a.Credited != 1 {
		t.Errorf("statements %d credited %d", a.Statements, a.Credited)
	}
	b := ix.Analyze("The cost of the bridge is stated at the following level in the article, as quoted here. " + text["a-en"])
	if b.Statements != 1 || b.Credited != 0 {
		t.Errorf("the title word in running prose, or a bare quote, is not a credit: %d of %d", b.Credited, b.Statements)
	}
	c := ix.Analyze("The cost of the bridge is stated at the following level in the article, as quoted here (Bridge): " + text["a-en"])
	if c.Credited != 1 {
		t.Error("the title in a citation credits the quote")
	}
}

func TestAuthoredLanguage(t *testing.T) {
	f, text := fixture()
	ix := NewIndex(f.Docs, text, nil)
	fr := "Les deux sources ne s'accordent pas sur le coût de construction du viaduc, et cette différence importante n'est expliquée par aucun des deux articles, ce qui reste une question ouverte pour les utilisateurs de la base de connaissances. Il faudrait vérifier les chiffres auprès du concessionnaire avant de les reprendre dans un document officiel, puisque les deux pages ne donnent ni la même année ni la même méthode de calcul. " + text["a-fr"]
	en := "The two sources do not agree on the construction cost of the viaduct, and this significant difference is explained by neither of the two articles, which remains an open question for the readers of the knowledge base. The figures should be checked with the concession holder before they are used in an official document, since the two pages give neither the same year nor the same method of calculation. " + text["a-en"]
	if got := ix.Analyze(fr).AuthoredLang(); got != "fr" {
		t.Errorf("fr = %q", got)
	}
	if got := ix.Analyze(en).AuthoredLang(); got != "en" {
		t.Errorf("en = %q", got)
	}
	if got := ix.Analyze("Generated from 2 knowledge objects.\n\n" + text["a-en"]).AuthoredLang(); got != "" {
		t.Errorf("too little authored prose must give no language, got %q", got)
	}
}

func TestFlaggedAndTimeline(t *testing.T) {
	f, text := fixture()
	ix := NewIndex(f.Docs, text, nil)
	a := ix.Analyze("The two figures contradict each other and it is unclear which holds.")
	if !a.Flagged(RelContradicts) || !a.Flagged(RelUpdates) {
		t.Error("contradiction wording must flag both")
	}
	b := ix.Analyze("This value was previously lower and has since been revised upwards.")
	if b.Flagged(RelContradicts) || !b.Flagged(RelUpdates) {
		t.Error("update wording flags updates only")
	}
	if c := ix.Analyze("A plain sentence with no markers at all in it."); c.Flagged(RelContradicts) || c.Flagged(RelUpdates) {
		t.Error("no markers, no flag")
	}
	if !ix.Analyze("1889: built.\n\n1957: raised.\n\n2022: antenna replaced.").TimelineOrdered() {
		t.Error("ascending years are a timeline")
	}
	if ix.Analyze("2022: antenna.\n\n1889: built.\n\n1957: raised.").TimelineOrdered() {
		t.Error("shuffled years are not")
	}
}

func TestFatNeedsSeveralDocsInBothLanguages(t *testing.T) {
	f, text := fixture()
	f.Topics[0].Fat = true
	f.index()
	ix := NewIndex(f.Docs, text, nil)
	r := f.Requests[0]
	r.MinDocs = 2
	one := f.ScoreRequest(ix, r, Response{Text: text["a-en"]})
	if one.DocsOK {
		t.Error("a single document is never enough for a fat topic")
	}
	two := f.ScoreRequest(ix, r, Response{Text: text["a-en"] + "\n\n" + text["a-fr"]})
	if !two.DocsOK {
		t.Errorf("two documents in both languages: %+v", two)
	}
}

func TestValidateCatchesBrokenGroundTruth(t *testing.T) {
	f, text := fixture()
	if errs := f.Validate(text); len(errs) != 0 {
		t.Fatalf("clean fixture: %v", errs)
	}
	text["a-en"] = "No figure here."
	if errs := f.Validate(text); len(errs) == 0 {
		t.Error("an anchor missing from the text must be reported")
	}
	f2, text2 := fixture()
	f2.Requests[0].Relations = []string{"nope"}
	f2.Requests[0].Items = []string{"j"}
	if errs := f2.Validate(text2); len(errs) < 2 {
		t.Errorf("unknown relation and foreign item: %v", errs)
	}
}

func TestAggregateAgainstTheBar(t *testing.T) {
	pass := RequestScore{Intent: IntentFact, Recall: 1, RecallEN: Frac{1, 1}, RecallFR: Frac{1, 1}, Precision: 1,
		Relations: []RelScore{{Type: RelContradicts, Surfaced: true}}, AuthorLang: "en", Statements: 2, Credited: 2, CreditRate: 1, ItemCredit: 1,
		Judge: map[string]*Rub{"m": {Structure: 5}}}
	rep := Aggregate("s", []RequestScore{pass}, []string{"en"}, "m", DefaultBar)
	if !rep.Pass {
		t.Errorf("a perfect run must pass: %+v", rep.Criteria)
	}
	bad := pass
	bad.AuthorLang = ""
	bad.Statements, bad.CreditRate = 0, -1
	bad.Relations = []RelScore{{Type: RelContradicts, BothSeen: true}}
	rep = Aggregate("s", []RequestScore{bad}, []string{"en", "fr"}, "m", DefaultBar)
	if rep.Pass {
		t.Error("no authored language, no credits, no flagged contradiction must fail")
	}
	failed := map[string]bool{}
	for _, c := range rep.Criteria {
		if !c.Pass {
			failed[c.Name] = true
		}
	}
	for _, name := range []string{"answer in instance language", "statements credited", "contradictions surfaced"} {
		if !failed[name] {
			t.Errorf("%q should fail: %+v", name, rep.Criteria)
		}
	}
	if !strings.Contains(rep.Markdown(), "FAIL") {
		t.Error("report must say FAIL")
	}
}

func TestParseVerdict(t *testing.T) {
	n, flag, ok := ParseVerdict("Some reasoning with Structure: 2 inline.\nStructure: 4\nRelations flagged: Yes\n")
	if !ok || n != 4 || flag != "yes" {
		t.Errorf("got %d %q %v", n, flag, ok)
	}
	if _, _, ok := ParseVerdict("Structure: 4"); ok {
		t.Error("both lines are required")
	}
	if _, _, ok := ParseVerdict("Structure: 9\nRelations flagged: no"); ok {
		t.Error("scores above 5 are not verdicts")
	}
}

func TestJudgeRetriesAreNotAnswers(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req chatReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "m" || req.Temperature != 0 {
			t.Errorf("request = %+v", req)
		}
		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":""},"finish_reason":"length"}]}`))
		case 3:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"no verdict"}}]}`))
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok\nStructure: 3\nRelations flagged: na"}}]}`))
		}
	}))
	defer srv.Close()
	j, err := NewJudge(JudgeConfig{Endpoint: srv.URL, Model: "m", PerMin: 6000, Attempts: 5, Backoff: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	rub := j.Grade(context.Background(), "p", false)
	if rub.Structure != 3 || rub.Flag != "na" || rub.Attempts != 4 || rub.Err != "" {
		t.Errorf("rub = %+v", rub)
	}
}

func TestJudgeGivesUpAndPaces(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	j, _ := NewJudge(JudgeConfig{Endpoint: srv.URL, Model: "m", PerMin: 6000, Attempts: 4})
	if rub := j.Grade(context.Background(), "p", false); rub.Structure != 0 || rub.Err == "" || calls.Load() != 1 {
		t.Errorf("a 400 is not retried: %+v after %d calls", rub, calls.Load())
	}
	p, _ := NewJudge(JudgeConfig{Endpoint: srv.URL, Model: "m", PerMin: 600, Attempts: 1})
	t0 := time.Now()
	for i := 0; i < 3; i++ {
		p.Grade(context.Background(), "p", false)
	}
	if d := time.Since(t0); d < 150*time.Millisecond {
		t.Errorf("600/min means 100 ms apart; three calls took %v", d)
	}
}

func TestPromptKeepsFormOnlyAndCutsLongResponses(t *testing.T) {
	r := Request{Lang: "en", Intent: IntentTimeline, Text: "timeline?"}
	p, cut := Prompt(r, strings.Repeat("x", maxJudgeChars+10), nil)
	if !cut || !strings.Contains(p, "[response cut here]") || !strings.Contains(p, Rubrics[IntentTimeline]) || !strings.Contains(p, "answer na") {
		t.Errorf("prompt = %.300s", p)
	}
	p, cut = Prompt(r, "short", []string{"(contradicts) A versus B"})
	if cut || !strings.Contains(p, "A versus B") || strings.Contains(p, "answer na") {
		t.Error("claims switch the relation question on")
	}
}

func TestReasonOfKeepsReasoningDropsVerdictLines(t *testing.T) {
	got := reasonOf("The answer leads.\nIt then lists documents.\nStructure: 2\nRelations flagged: no\n")
	if got != "The answer leads.\nIt then lists documents." {
		t.Fatalf("reason = %q", got)
	}
	long := strings.Repeat("x", maxReasonRunes+50) + "\nStructure: 3\nRelations flagged: na"
	if r := []rune(reasonOf(long)); len(r) != maxReasonRunes {
		t.Fatalf("long reason has %d runes", len(r))
	}
}
