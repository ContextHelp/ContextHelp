package pipeline

import (
	"reflect"
	"testing"
)

func stageStep(name string, resources ...string) PipelineStep {
	return &stubStep{name: name, contract: StepContract{Resources: resources}}
}

func stepNames(p *Pipeline) []string {
	var out []string
	for _, s := range p.Steps {
		out = append(out, s.Name())
	}
	return out
}

// The fetch stage is the leading run of steps before the first one that
// calls a model; the strategy is the step that fetches.
func TestFetchStage_StopsAtFirstModelStep(t *testing.T) {
	cases := []struct {
		name      string
		steps     []PipelineStep
		wantSteps []string
		wantFetch string
	}{
		{"llm", []PipelineStep{
			stageStep("url_fetcher", ResourceNetwork), stageStep("html_cleaner"), stageStep("text_cleaner"),
			stageStep("sectioner", ResourceLLM), stageStep("tail"),
		}, []string{"url_fetcher", "html_cleaner", "text_cleaner"}, "url_fetcher"},
		{"embedding", []PipelineStep{
			stageStep("github_repo_fetcher", ResourceNetwork), stageStep("github_repo_mapper"),
			stageStep("embedding", ResourceEmbedding),
		}, []string{"github_repo_fetcher", "github_repo_mapper"}, "github_repo_fetcher"},
		{"vision", []PipelineStep{
			stageStep("url_fetcher", ResourceNetwork), stageStep("describe", ResourceVision),
		}, []string{"url_fetcher"}, "url_fetcher"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stage, fetch := FetchStage(&Pipeline{PipelineName: "p", Steps: tc.steps})
			if stage == nil {
				t.Fatal("stage = nil, want the leading steps")
			}
			if got := stepNames(stage); !reflect.DeepEqual(got, tc.wantSteps) {
				t.Errorf("steps = %v, want %v", got, tc.wantSteps)
			}
			if fetch != tc.wantFetch {
				t.Errorf("fetch step = %q, want %q", fetch, tc.wantFetch)
			}
			if stage.PipelineName != "p" {
				t.Errorf("PipelineName = %q, want p", stage.PipelineName)
			}
		})
	}
}

// A pipeline that fetches nothing before its first model step has no
// fetch stage.
func TestFetchStage_NoFetchStep(t *testing.T) {
	for name, steps := range map[string][]PipelineStep{
		"text":       {stageStep("text_cleaner"), stageStep("tagger", ResourceLLM)},
		"fetchAfter": {stageStep("sectioner", ResourceLLM), stageStep("url_fetcher", ResourceNetwork)},
		"empty":      nil,
	} {
		if stage, fetch := FetchStage(&Pipeline{Steps: steps}); stage != nil || fetch != "" {
			t.Errorf("%s: got %v %q, want no stage", name, stage, fetch)
		}
	}
}

// installedStub is an installed (out-of-process) step.
type installedStub struct{ *stubStep }

func (installedStub) Installed() {}

// The preview runs built-in steps only: the stage ends at the first
// installed step, wrapped by a contract override or not.
func TestFetchStage_StopsAtFirstInstalledStep(t *testing.T) {
	installed := installedStub{&stubStep{name: "my_scraper"}}
	for name, inst := range map[string]PipelineStep{
		"bare":       installed,
		"overridden": ApplyOverride(installed, StepOverride{AddProduces: []string{"X"}}),
	} {
		t.Run(name, func(t *testing.T) {
			stage, fetch := FetchStage(&Pipeline{Steps: []PipelineStep{
				stageStep("url_fetcher", ResourceNetwork), stageStep("html_cleaner"),
				inst, stageStep("text_cleaner"), stageStep("tagger", ResourceLLM),
			}})
			if stage == nil {
				t.Fatal("stage = nil")
			}
			if got := stepNames(stage); !reflect.DeepEqual(got, []string{"url_fetcher", "html_cleaner"}) {
				t.Errorf("steps = %v, want url_fetcher html_cleaner", got)
			}
			if fetch != "url_fetcher" {
				t.Errorf("fetch = %q", fetch)
			}
		})
	}
	// An installed step that fetches is not a fetch stage the preview runs.
	netInstalled := installedStub{&stubStep{name: "net_scraper", contract: StepContract{Resources: []string{ResourceNetwork}}}}
	if stage, _ := FetchStage(&Pipeline{Steps: []PipelineStep{netInstalled, stageStep("url_fetcher", ResourceNetwork)}}); stage != nil {
		t.Errorf("stage = %v, want none: the first step is installed", stepNames(stage))
	}
}
