package eval

import (
	"context"
	"strings"
	"testing"

	lateral "github.com/ideacrafterslabs/ctxt/internal/lateral"
)

const authorFixtures = `
{"event":{"source_url":"https://x.com/i/web/status/1","hints":{"authors":[{"handle":"jack","platform":"x"}]}},"expect":{"strategy_id":"s","min_candidates":1,"candidate_urls":["https://x.com/jack"]}}
{"event":{"source_url":"https://x.com/i/web/status/2","hints":{"authors":[{"handle":"jack","platform":"x"}]}},"known_identity_keys":["x/profile/jack"],"expect":{"strategy_id":"s","absent_urls":["https://x.com/jack"]}}
`

type authorStub struct{}

func (authorStub) ID() string                     { return "s" }
func (authorStub) Family() lateral.StrategyFamily { return lateral.FamilyPlatform }
func (authorStub) Applies(context.Context, lateral.CapturedEvent) lateral.AppliesResult {
	return lateral.AppliesResult{Matches: true, Specificity: 1}
}
func (authorStub) Probe(_ context.Context, ev lateral.CapturedEvent, _ lateral.ActiveContext) ([]lateral.Candidate, error) {
	var out []lateral.Candidate
	for _, a := range ev.Hints.Authors {
		out = append(out, lateral.Candidate{URL: "https://x.com/" + a.Handle, Strategy: "s", IdentityKey: "x/profile/" + a.Handle})
	}
	return out, nil
}
func (authorStub) Preconditions() []string { return nil }

func replayAuthors(t *testing.T) ReplayReport {
	t.Helper()
	fx, err := DecodeFixtures(strings.NewReader(authorFixtures))
	if err != nil {
		t.Fatal(err)
	}
	reg := lateral.NewRegistry()
	reg.Register(authorStub{})
	return ReplayFixtures(context.Background(), reg, fx)
}

func TestReplay_AuthorHintsAndKnownKeysSplitCandidates(t *testing.T) {
	r := replayAuthors(t)
	if got := r.Results[0].Candidates; len(got) != 1 || got[0].URL != "https://x.com/jack" {
		t.Fatalf("new author: %+v", got)
	}
	if got := r.Results[1].Candidates; len(got) != 0 {
		t.Fatalf("known author still a candidate: %+v", got)
	}
	if got := r.Results[1].EdgeOnly; len(got) != 1 || got[0].IdentityKey != "x/profile/jack" {
		t.Fatalf("known author not edge-only: %+v", got)
	}
}

func TestComputeMetrics_CandidateChecksPassAndFail(t *testing.T) {
	r := replayAuthors(t)
	m := ComputeMetrics(r)
	if m.CandidateChecks.Total != 2 || m.CandidateChecks.Passed != 2 || len(m.CandidateChecks.Failures) != 0 {
		t.Fatalf("checks %+v", m.CandidateChecks)
	}
	// Break the expectation: the new author is demanded absent.
	r.Results[0].Fixture.Expect.AbsentURLs = []string{"https://x.com/jack"}
	m = ComputeMetrics(r)
	if m.CandidateChecks.Passed != 1 || len(m.CandidateChecks.Failures) != 1 {
		t.Fatalf("checks %+v", m.CandidateChecks)
	}
	r.Results[0].Fixture.Expect.AbsentURLs = nil
	r.Results[0].Fixture.Expect.MinCandidates = 2
	if m = ComputeMetrics(r); len(m.CandidateChecks.Failures) != 1 {
		t.Fatalf("min_candidates not enforced: %+v", m.CandidateChecks)
	}
}
