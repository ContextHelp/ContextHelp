package rederive

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

const (
	frText = `La Révolution française est une période de bouleversements sociaux et politiques dans l'histoire de France, qui commence en 1789. Les États généraux sont convoqués pour répondre à la crise financière, mais les députés du tiers état se déclarent Assemblée nationale.`
	enText = `The French Revolution was a period of political and societal change in France that began with the Estates General of 1789. Many of its ideas are considered fundamental principles of liberal democracy, and its values remain central to modern political discourse.`
	xxText = `xq7 zk9 xq7 zk9 xq7 zk9 xq7 zk9 xq7 zk9 xq7 zk9`
)

// withTexts gives the job the document text of each object.
func (f *fixture) withTexts(texts map[string]string) {
	f.job.Text = func(_ context.Context, id string) (string, error) {
		txt, ok := texts[id]
		if !ok {
			return "", errors.New("no text for " + id)
		}
		return txt, nil
	}
}

func (f *fixture) corpus() {
	f.add("fr1", "alpha@v1", alphaOld)
	f.add("fr2", "alpha@v1", alphaOld)
	f.add("en1", "alpha@v1", alphaOld)
	f.add("xx1", "alpha@v1", alphaOld)
	f.add("cur", "alpha@v1", alphaNew) // current: not part of any count
	f.withTexts(map[string]string{"fr1": frText, "fr2": frText, "en1": enText, "xx1": xxText, "cur": frText})
}

func TestPlan_CountsStaleObjectsByStepAndLanguage(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	plan, err := f.job.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Stale != 4 || plan.Selected != 4 {
		t.Fatalf("stale/selected = %d/%d, want 4/4: %+v", plan.Stale, plan.Selected, plan)
	}
	wantLang := map[string]int{"fr": 2, "en": 1, UnknownLanguage: 1}
	if !mapsEqual(plan.ByLanguage, wantLang) {
		t.Errorf("by language = %v, want %v", plan.ByLanguage, wantLang)
	}
	// Step "b" is the one the fake pipeline re-versioned.
	if !mapsEqual(plan.ByStep["b"], wantLang) || len(plan.ByStep) != 1 {
		t.Errorf("by step = %v, want only b: %v", plan.ByStep, wantLang)
	}
	// A plan changes nothing.
	if f.stale() != 4 || len(f.svc.called()) != 0 {
		t.Errorf("plan wrote: stale=%d calls=%v", f.stale(), f.svc.called())
	}
}

func TestPlan_SelectedFollowsTheLanguageFilter(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.job.Languages = []string{"fr"}
	plan, err := f.job.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Stale != 4 || plan.Selected != 2 {
		t.Fatalf("stale/selected = %d/%d, want 4/2", plan.Stale, plan.Selected)
	}
}

func TestPlan_DeferredGroupsAreReportedNotCounted(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.svc.plans["alpha"] = service.ReanalysisPlan{
		LocalityReport: pipeline.LocalityReport{Locality: pipeline.LocalityHosted}, Pipeline: "alpha@v1", Steps: []string{"a", "b"}}
	plan, err := f.job.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Stale != 0 || len(plan.Deferred) != 1 || plan.Deferred[0].Objects != 4 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestRun_LanguageFilterHandlesOnlyThoseAndLeavesTheRestStale(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.job.Languages = []string{"fr"}
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != 2 || res.Filtered != 2 {
		t.Fatalf("result = %+v", res)
	}
	got := f.svc.called()
	slices.Sort(got)
	if !slices.Equal(got, []string{"fr1", "fr2"}) {
		t.Fatalf("re-derived %v", got)
	}
	if f.sigOf("en1") != alphaOld || f.sigOf("xx1") != alphaOld {
		t.Errorf("filtered objects must keep their stored signature")
	}
	if f.skips(res.Target)["en1"] != "" {
		t.Errorf("a filtered object gets no skip record")
	}
	// Resume: a later run for the rest picks up exactly what is left.
	f.svc.calls = nil
	f.job.Languages = nil
	res, err = f.run()
	if err != nil {
		t.Fatal(err)
	}
	got = f.svc.called()
	slices.Sort(got)
	if res.Processed != 2 || !slices.Equal(got, []string{"en1", "xx1"}) || f.stale() != 0 {
		t.Fatalf("second run = %+v, re-derived %v, stale %d", res, got, f.stale())
	}
}

func TestRun_LanguageFilterNeedsTheText(t *testing.T) {
	f := newFixture(t)
	f.add("o1", "alpha@v1", alphaOld)
	f.job.Languages = []string{"fr"}
	f.job.Text = nil
	if _, err := f.run(); err == nil {
		t.Fatal("a language filter without a text source must be refused")
	}
	if len(f.svc.called()) != 0 {
		t.Fatal("nothing may run")
	}
}

func TestRun_BudgetStopsTheRunOverTheCeiling(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.svc.cost = 0.10
	f.job.Budget = 0.25
	res, err := f.run()
	if !errors.Is(err, upgrade.ErrBudgetExceeded) {
		t.Fatalf("err = %v, want budget exceeded", err)
	}
	// The object that crossed the ceiling is done (its cost is spent); the
	// rest stay stale for a later run.
	if res.Processed != 3 || !res.Interrupted || res.CostUSD < 0.29 {
		t.Fatalf("result = %+v", res)
	}
	if f.stale() != 1 {
		t.Errorf("stale = %d, want 1 left for the next run", f.stale())
	}
}

func TestRun_NoBudgetKeepsHostedGroupsDeferred(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.svc.plans["alpha"] = service.ReanalysisPlan{
		LocalityReport: pipeline.LocalityReport{Locality: pipeline.LocalityHosted}, Pipeline: "alpha@v1", Steps: []string{"a", "b"}}
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != 0 || len(res.Deferred) != 1 || len(f.svc.called()) != 0 {
		t.Fatalf("result = %+v", res)
	}
}

func TestRun_BudgetAllowsHostedGroups(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.svc.plans["alpha"] = service.ReanalysisPlan{
		LocalityReport: pipeline.LocalityReport{Locality: pipeline.LocalityHosted}, Pipeline: "alpha@v1", Steps: []string{"a", "b"}}
	f.job.Budget = 5
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != 4 || len(res.Deferred) != 0 {
		t.Fatalf("result = %+v", res)
	}
}

func TestRun_UnavailablePipelineStaysDeferredUnderABudget(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.svc.plans["alpha"] = service.ReanalysisPlan{
		LocalityReport: pipeline.LocalityReport{Locality: pipeline.LocalityUnavailable}, Pipeline: "alpha@v1", Steps: []string{"a", "b"}}
	f.job.Budget = 5
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != 0 || len(res.Deferred) != 1 {
		t.Fatalf("result = %+v", res)
	}
}

func TestRun_UnpricedCallStopsABudgetedRun(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.job.Budget = 5
	f.svc.result = func(string, service.ReanalyzeOptions) error { return upgrade.ErrUnpricedModel }
	res, err := f.run()
	if !errors.Is(err, upgrade.ErrUnpricedModel) {
		t.Fatalf("err = %v", err)
	}
	if res.Processed != 0 || f.stale() != 4 {
		t.Fatalf("result = %+v, stale %d", res, f.stale())
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
