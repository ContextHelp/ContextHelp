package eval_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/lateral/daemon"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/eval"
)

// The committed fixtures hold against the real registry (as `ctxt lateral
// eval` builds it: no clients, no network): every candidate expectation
// passes (author discovery, known-author skipping) and dispatch stays at
// precision 1.00 / recall 1.00.
func TestFixtures_CandidateChecksAndScoresHold(t *testing.T) {
	cfg, err := daemon.LoadConfig(daemon.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.JIT.Enabled = false
	cfg.GitHub.EnableParent, cfg.GitHub.EnableGist, cfg.GitHub.EnableSecurityAdvisory = false, false, false
	reg, _ := daemon.Build(cfg, daemon.Deps{})

	root, _ := filepath.Abs("../../../testdata/eval/fixtures")
	matches, _ := filepath.Glob(filepath.Join(root, "*.jsonl"))
	if len(matches) == 0 {
		t.Fatal("no fixtures")
	}
	for _, path := range matches {
		rep, err := eval.Replay(context.Background(), reg, path)
		if err != nil {
			t.Fatal(err)
		}
		m := eval.ComputeMetrics(rep)
		for _, f := range m.CandidateChecks.Failures {
			t.Errorf("%s: candidate check: %s", filepath.Base(path), f)
		}
		for id, s := range m.Strategies {
			if s.Precision != 1 || s.Recall != 1 || s.NegativePass != 1 {
				t.Errorf("%s: %s scores %+v", filepath.Base(path), id, s)
			}
		}
	}
}
