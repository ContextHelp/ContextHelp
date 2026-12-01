package consolidation

import (
	"fmt"
	"sort"
	"strings"
)

// Bar is the pass bar. It was fixed before the first run and is the same on
// every rerun; change it only with a note in the findings document.
type Bar struct {
	Recall          float64 // mean item recall over requests
	RecallPerLang   float64 // item recall over items of each source language
	Precision       float64 // mean share of cited documents inside the topic
	Contradiction   float64 // share of expected contradictions surfaced
	Update          float64 // share of expected updates surfaced
	Language        float64 // share of runs written in the instance language
	CreditStatement float64 // share of requests whose statements are all credited
	CreditItem      float64 // mean share of expected items quoted and attributed
	StructureFit    float64 // share of requests the judge scores at least StructureMin
	StructureIntent float64 // same, lowest allowed per intent
	StructureMin    int
	Fat             float64 // share of fat-topic requests drawing on enough documents in both languages
}

// DefaultBar is the bar of record.
var DefaultBar = Bar{
	Recall: 0.80, RecallPerLang: 0.75, Precision: 0.80,
	Contradiction: 0.80, Update: 0.80, Language: 0.95,
	CreditStatement: 0.90, CreditItem: 0.80,
	StructureFit: 0.80, StructureIntent: 0.60, StructureMin: 4, Fat: 0.90,
}

// Criterion is one line of the verdict.
type Criterion struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Need   float64 `json:"need"`
	N      int     `json:"n"`
	Pass   bool    `json:"pass"`
	Detail string  `json:"detail,omitempty"`
}

// IntentRow is the per-intent breakdown of a surface.
type IntentRow struct {
	Intent      string  `json:"intent"`
	N           int     `json:"n"`
	Recall      float64 `json:"recall"`
	Precision   float64 `json:"precision"`
	Surfaced    float64 `json:"relations_surfaced"` // -1 when the intent expects none
	LangOK      float64 `json:"language_ok"`
	CreditOK    float64 `json:"credit_ok"`
	StructureOK float64 `json:"structure_ok"` // -1 when ungraded
}

// SurfaceReport is the verdict for one surface.
type SurfaceReport struct {
	Surface  string      `json:"surface"`
	Runs     int         `json:"runs"`
	Criteria []Criterion `json:"criteria"`
	Intents  []IntentRow `json:"intents"`
	Pass     bool        `json:"pass"`
}

// tally counts what the criteria need over one surface's scores.
type tally struct {
	rec, prec, credit             []float64
	enN, enD, frN, frD            int
	conN, conD, updN, updD        int
	credOK, fatOK, fatN           int
	langOK, langN, stOK, stN, all int
}

func (t *tally) add(s RequestScore, instances []string, mainJudge string, bar Bar) {
	t.all++
	t.rec = append(t.rec, s.Recall)
	t.prec = append(t.prec, clampPrecision(s))
	t.credit = append(t.credit, s.ItemCredit)
	t.enN, t.enD, t.frN, t.frD = t.enN+s.RecallEN.N, t.enD+s.RecallEN.D, t.frN+s.RecallFR.N, t.frD+s.RecallFR.D
	for _, r := range s.Relations {
		switch r.Type {
		case RelContradicts:
			t.conD++
			t.conN += b2i(r.Surfaced)
		case RelUpdates:
			t.updD++
			t.updN += b2i(r.Surfaced)
		}
	}
	t.credOK += b2i(creditOK(s))
	if s.Fat {
		t.fatN++
		t.fatOK += b2i(s.DocsOK)
	}
	for _, inst := range instancesOf(s, instances) {
		t.langN++
		t.langOK += b2i(s.AuthorLang == inst)
	}
	if j := s.Judge[mainJudge]; j != nil && j.Structure > 0 {
		t.stN++
		t.stOK += b2i(j.Structure >= bar.StructureMin)
	}
}

// clampPrecision counts a response that cites nothing as precision 0.
func clampPrecision(s RequestScore) float64 {
	if s.Precision < 0 {
		return 0
	}
	return s.Precision
}

// creditOK: the response has statements and each one is credited.
func creditOK(s RequestScore) bool { return s.Statements > 0 && s.CreditRate >= 0.95 }

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Aggregate scores one surface against the bar. instances are the instance
// languages the runs are scored against; mainJudge names the judge whose
// structure verdict counts ("" when ungraded).
func Aggregate(surface string, scores []RequestScore, instances []string, mainJudge string, bar Bar) SurfaceReport {
	rep := SurfaceReport{Surface: surface, Runs: len(scores)}
	var t tally
	for _, s := range scores {
		t.add(s, instances, mainJudge, bar)
	}
	add := func(name string, v, need float64, n int, detail string) {
		if n == 0 {
			detail += " (not applicable: no such case in this run)"
		}
		rep.Criteria = append(rep.Criteria, Criterion{Name: name, Value: v, Need: need, N: n, Pass: n == 0 || v >= need, Detail: detail})
	}
	add("item recall", mean(t.rec), bar.Recall, len(t.rec), "")
	add("item recall, English items", ratio(t.enN, t.enD), bar.RecallPerLang, t.enD, "")
	add("item recall, French items", ratio(t.frN, t.frD), bar.RecallPerLang, t.frD, "")
	add("document precision", mean(t.prec), bar.Precision, len(t.prec), "cited documents inside the topic; nothing cited counts 0")
	add("contradictions surfaced", ratio(t.conN, t.conD), bar.Contradiction, t.conD, "both sides present and flagged as conflicting")
	add("updates surfaced", ratio(t.updN, t.updD), bar.Update, t.updD, "both values present and flagged as newer")
	add("answer in instance language", ratio(t.langOK, t.langN), bar.Language, t.langN, "authored prose, outside quotes; at least 40 words")
	add("statements credited", ratio(t.credOK, t.all), bar.CreditStatement, t.all, "every statement block quotes its source passage verbatim and names the document")
	add("items quoted and attributed", mean(t.credit), bar.CreditItem, len(t.credit), "")
	if t.stN > 0 {
		add("structure fit (judge)", ratio(t.stOK, t.stN), bar.StructureFit, t.stN, fmt.Sprintf("score >= %d of 5", bar.StructureMin))
	} else {
		rep.Criteria = append(rep.Criteria, Criterion{Name: "structure fit (judge)", Need: bar.StructureFit, Detail: "not graded"})
	}
	if t.fatN > 0 {
		add("fat topics: several documents, both languages", ratio(t.fatOK, t.fatN), bar.Fat, t.fatN, "")
	}
	rep.Intents = intentRows(scores, instances, mainJudge, bar)
	for _, row := range rep.Intents {
		if row.StructureOK >= 0 && row.StructureOK < bar.StructureIntent {
			rep.Criteria = append(rep.Criteria, Criterion{Name: "structure fit, intent " + row.Intent, Value: row.StructureOK, Need: bar.StructureIntent, N: row.N})
		}
	}
	rep.Pass = true
	for _, c := range rep.Criteria {
		rep.Pass = rep.Pass && c.Pass
	}
	return rep
}

// intentRows breaks a surface down by intent.
func intentRows(scores []RequestScore, instances []string, mainJudge string, bar Bar) []IntentRow {
	byIntent := map[string][]RequestScore{}
	for _, s := range scores {
		byIntent[s.Intent] = append(byIntent[s.Intent], s)
	}
	var rows []IntentRow
	for _, in := range Intents {
		ss := byIntent[in]
		if len(ss) == 0 {
			continue
		}
		var t tally
		var sN, sD, cOK int
		for _, s := range ss {
			t.add(s, instances, mainJudge, bar)
			for _, r := range s.Relations {
				sD++
				sN += b2i(r.Surfaced)
			}
			cOK += b2i(creditOK(s))
		}
		row := IntentRow{Intent: in, N: len(ss), Recall: mean(t.rec), Precision: mean(t.prec), Surfaced: -1, StructureOK: -1,
			LangOK: ratio(t.langOK, t.langN), CreditOK: ratio(cOK, len(ss))}
		if sD > 0 {
			row.Surfaced = ratio(sN, sD)
		}
		if t.stN > 0 {
			row.StructureOK = ratio(t.stOK, t.stN)
		}
		rows = append(rows, row)
	}
	return rows
}

// instancesOf is the instance languages a run is scored against: the one it
// was asked under, or every configured one when the surface has no setting.
func instancesOf(s RequestScore, all []string) []string {
	if s.Instance != "" {
		return []string{s.Instance}
	}
	return all
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t / float64(len(v))
}

func ratio(n, d int) float64 {
	if d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

// Markdown renders a surface report as tables.
func (r SurfaceReport) Markdown() string {
	var b strings.Builder
	verdict := "FAIL"
	if r.Pass {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "### Surface `%s`: %s (%d runs)\n\n| criterion | value | bar | n | |\n|---|---|---|---|---|\n", r.Surface, verdict, r.Runs)
	for _, c := range r.Criteria {
		v := fmt.Sprintf("%.2f", c.Value)
		if c.N == 0 {
			v = "n/a"
		}
		mark := "fail"
		if c.Pass {
			mark = "pass"
		}
		fmt.Fprintf(&b, "| %s | %s | %.2f | %d | %s |\n", c.Name, v, c.Need, c.N, mark)
	}
	b.WriteString("\n| intent | n | recall | precision | relations surfaced | language | credit | structure |\n|---|---|---|---|---|---|---|---|\n")
	for _, row := range r.Intents {
		fmt.Fprintf(&b, "| %s | %d | %.2f | %.2f | %s | %.2f | %.2f | %s |\n", row.Intent, row.N, row.Recall, row.Precision,
			opt(row.Surfaced), row.LangOK, row.CreditOK, opt(row.StructureOK))
	}
	return b.String()
}

func opt(v float64) string {
	if v < 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.2f", v)
}

// BarMarkdown renders the bar as a table.
func BarMarkdown(b Bar) string {
	rows := [][2]string{
		{"item recall (mean over requests)", fmt.Sprintf(">= %.2f", b.Recall)},
		{"item recall, English items and French items, each", fmt.Sprintf(">= %.2f", b.RecallPerLang)},
		{"document precision", fmt.Sprintf(">= %.2f", b.Precision)},
		{"contradictions surfaced", fmt.Sprintf(">= %.2f", b.Contradiction)},
		{"updates surfaced", fmt.Sprintf(">= %.2f", b.Update)},
		{"answer in instance language, en and fr instances", fmt.Sprintf(">= %.2f", b.Language)},
		{"statements credited (share of requests)", fmt.Sprintf(">= %.2f", b.CreditStatement)},
		{"items quoted and attributed", fmt.Sprintf(">= %.2f", b.CreditItem)},
		{fmt.Sprintf("structure fit, judge score >= %d, overall", b.StructureMin), fmt.Sprintf(">= %.2f", b.StructureFit)},
		{"structure fit, every intent", fmt.Sprintf(">= %.2f", b.StructureIntent)},
		{"fat topics: enough documents in both languages", fmt.Sprintf(">= %.2f", b.Fat)},
	}
	var s strings.Builder
	s.WriteString("| criterion | bar |\n|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&s, "| %s | %s |\n", r[0], r[1])
	}
	return s.String()
}

// GroupBySurface splits scores by surface, in a stable order.
func GroupBySurface(scores []RequestScore) ([]string, map[string][]RequestScore) {
	m := map[string][]RequestScore{}
	for _, s := range scores {
		m[s.Surface] = append(m[s.Surface], s)
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names, m
}
