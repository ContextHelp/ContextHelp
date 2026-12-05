package builtins

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

func TestAllDefsRegistered(t *testing.T) {
	d := Defs()
	// Verify that the core set of pipelines is always present.
	// New pipelines may be added over time; this list represents the stable baseline.
	required := []string{
		"text.short", "text.long",
		"image.ocr", "image.analysis",
		"audio.transcribe", "video.full", "video.audio_only",
		"doc.pdf", "doc.markdown", "doc.code", "doc.office", "subtitle.import",
		"url.generic", "url.repo", "url.interactive", "url.authenticated",
		"feed.sync",
		"batch.jsonl", "batch.csv", "batch.tsv",
		"import.twitter", "import.linkedin.posts", "import.linkedin.articles",
	}
	for _, name := range required {
		if _, ok := d[name]; !ok {
			t.Errorf("missing pipeline def %q", name)
		}
	}
}

func TestAllStepsResolve(t *testing.T) {
	for name, d := range Defs() {
		for _, step := range d.Steps {
			s, err := resolveStep(step, BuildOpts{Factory: stubProviders()})
			if err != nil {
				t.Errorf("pipeline %q: step %q failed to resolve: %v", name, step, err)
				continue
			}
			if s == nil {
				t.Errorf("pipeline %q: step %q resolved to nil", name, step)
			}
		}
	}
}

func TestRegistryBuildsAllPipelines(t *testing.T) {
	r := Registry()
	names := r.List()

	// Verify that the core set of pipelines is present in the registry.
	// The registry may contain additional pipelines; we check membership, not an exact list.
	// Pipelines with provider requirements (video.*, url.interactive, url.authenticated)
	// are skipped when their providers are absent; they are not listed here.
	// Only list pipelines that have NO provider requirements and are always registered.
	// Capability-gated pipelines (audio.*, image.*, video.*, url.interactive, url.authenticated)
	// are skipped when providers are absent — tested separately in TestAllDefsRegistered.
	required := []string{
		"batch.csv", "batch.jsonl", "batch.tsv",
		"doc.code", "doc.markdown", "doc.office", "doc.pdf",
		"feed.sync", "subtitle.import", "text.long", "text.short",
		"url.generic", "url.repo",
		"import.twitter", "import.linkedin.posts", "import.linkedin.articles",
	}

	nameSet := make(map[string]struct{}, len(names))
	for _, n := range names {
		nameSet[n] = struct{}{}
	}
	for _, name := range required {
		if _, ok := nameSet[name]; !ok {
			t.Errorf("pipeline %q missing from registry; registered: %v", name, names)
		}
	}
}

func TestSelectPipelineByExtension(t *testing.T) {
	r := Registry()

	tests := []struct {
		input string
		want  string
	}{
		{"/tmp/photo.png", "image.ocr"},
		{"/tmp/photo.JPG", "image.ocr"},
		{"/tmp/photo.jpeg", "image.ocr"},
		{"/tmp/photo.webp", "image.ocr"},
		{"/tmp/song.mp3", "audio.transcribe"},
		{"/tmp/song.wav", "audio.transcribe"},
		{"/tmp/song.flac", "audio.transcribe"},
		{"/tmp/clip.mp4", "video.full"},
		{"/tmp/clip.mov", "video.full"},
		{"/tmp/clip.mkv", "video.full"},
		{"/tmp/doc.pdf", "doc.pdf"},
		{"/tmp/doc.md", "doc.markdown"},
		{"/tmp/doc.markdown", "doc.markdown"},
		{"/tmp/main.go", "doc.code"},
		{"/tmp/script.py", "doc.code"},
		{"/tmp/app.js", "doc.code"},
		{"/tmp/report.docx", "doc.office"},
	}
	for _, tt := range tests {
		got := r.SelectPipeline(tt.input, "")
		if got != tt.want {
			t.Errorf("SelectPipeline(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestSelectPipelineContentFallback(t *testing.T) {
	r := Registry()

	// Short text → text.short
	got := r.SelectPipeline("", "short text")
	if got != "text.short" {
		t.Errorf("short text: got %q, want text.short", got)
	}

	// Long text → text.long
	got = r.SelectPipeline("", strings.Repeat("word ", 200))
	if got != "text.long" {
		t.Errorf("long text: got %q, want text.long", got)
	}
}

func TestPipelineStepsMatchDef(t *testing.T) {
	r := Registry()
	for name, d := range Defs() {
		p, err := r.Get(name)
		if err != nil {
			// Pipelines with unsatisfied provider requirements are skipped at registration.
			if len(d.Providers) > 0 {
				continue
			}
			t.Errorf("Get(%q): %v", name, err)
			continue
		}
		// Step count may be less than def due to capability pruning (no factory = no providers).
		if len(p.Steps) > len(d.Steps) {
			t.Errorf("%q: step count: got %d, want <= %d", name, len(p.Steps), len(d.Steps))
			continue
		}
		if p.Description != d.Description {
			t.Errorf("%q: description: got %q, want %q", name, p.Description, d.Description)
		}
	}
}

func TestDefsHaveDescriptions(t *testing.T) {
	for name, d := range Defs() {
		if d.Description == "" {
			t.Errorf("pipeline %q has empty description", name)
		}
	}
}

func TestAllPipelinesValidateComposability(t *testing.T) {
	r := Registry()
	for _, name := range r.List() {
		p, err := r.Get(name)
		if err != nil {
			t.Errorf("Get(%q): %v", name, err)
			continue
		}
		if err := pipeline.ValidateComposability(p.Steps); err != nil {
			t.Errorf("pipeline %q composability: %v", name, err)
		}
	}
}

func TestStrictModeRejectsIncapable(t *testing.T) {
	// With a factory containing only stubs and strict mode, pipelines requiring capabilities should fail.
	f := providers.NewFactory(config.ProvidersConfig{
		OCR: config.ProviderBackendConfig{Backend: "stub"},
	}, nil)
	d := Defs()["image.ocr"]
	_, err := buildPipeline("image.ocr", d, BuildOpts{Factory: f}, true)
	if err == nil {
		t.Error("expected error in strict mode with stubbed opts for image.ocr")
	}
}

func TestMustRegisterPanicsOnDuplicate(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic on duplicate registration")
		}
	}()
	MustRegister("text.short", Def{Description: "duplicate"})
}

func TestInjectDedupStep(t *testing.T) {
	stepNames := []string{"typedetector", "embedding", "tagger"}

	// CheckSimilar disabled: no injection.
	out := InjectDedupStep(stepNames, config.DuplicatesConfig{CheckSimilar: false})
	if len(out) != len(stepNames) {
		t.Errorf("expected %d steps (no injection), got %d", len(stepNames), len(out))
	}

	// CheckSimilar enabled: dedup inserted after embedding.
	out = InjectDedupStep(stepNames, config.DuplicatesConfig{CheckSimilar: true})
	want := []string{"typedetector", "embedding", "dedup", "tagger"}
	if len(out) != len(want) {
		t.Fatalf("expected %d steps after injection, got %d: %v", len(want), len(out), out)
	}
	for i, s := range want {
		if out[i] != s {
			t.Errorf("step[%d]: got %q, want %q", i, out[i], s)
		}
	}
}

func TestSelectPipelineGitHub(t *testing.T) {
	r := Registry()

	// URLs arrive as the source; the starred export arrives as content.
	tests := []struct {
		desc    string
		source  string
		content string
		want    string
	}{
		// Specific sub-paths resolve before the repo catch-all.
		{
			desc:   "pull request",
			source: "https://github.com/torvalds/linux/pull/1234",
			want:   "url.github.pr",
		},
		{
			desc:   "issue",
			source: "https://github.com/torvalds/linux/issues/42",
			want:   "url.github.issue",
		},
		{
			desc:   "release",
			source: "https://github.com/cli/cli/releases/tag/v2.0.0",
			want:   "url.github.release",
		},
		// Repo root URL (two segments).
		{
			desc:   "repo root",
			source: "https://github.com/torvalds/linux",
			want:   "url.github.repo",
		},
		{
			desc:   "repo root trailing slash",
			source: "https://github.com/torvalds/linux/",
			want:   "url.github.repo",
		},
		// Profile: single segment, no repo path.
		{
			desc:   "user profile",
			source: "https://github.com/torvalds",
			want:   "url.github.profile",
		},
		{
			desc:   "org profile",
			source: "https://github.com/nomic-ai",
			want:   "url.github.profile",
		},
		{
			desc:   "profile with tab param",
			source: "https://github.com/monk1337?tab=repositories",
			want:   "url.github.profile",
		},
		// Starred: payload-based via ContentTest.
		{
			desc: "starred repo payload",
			content: "Repository: torvalds/linux\nURL: https://github.com/torvalds/linux\n" +
				"Source: starred\nLanguage: C\nStars: 180000\n\nDescription:\nLinux kernel source tree",
			want: "url.github.starred",
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			got := r.SelectPipeline(tt.source, tt.content)
			if got != tt.want {
				t.Errorf("SelectPipeline(%q, %q) = %q, want %q", tt.source, tt.content, got, tt.want)
			}
		})
	}
}

func TestDedupStepRegistered(t *testing.T) {
	s, err := resolveStep("dedup", BuildOpts{})
	if err != nil {
		t.Fatalf("dedup step should be registered: %v", err)
	}
	if s == nil {
		t.Fatal("dedup step resolved to nil")
	}
	if s.Name() != "dedup" {
		t.Errorf("name: got %q, want dedup", s.Name())
	}
}

// TestSelectPipelineGitHubScheme: every github.* URL pattern tolerates an
// http scheme, a www. host prefix and any scheme/host case, and still
// outranks url.repo and url.generic.
func TestSelectPipelineGitHubScheme(t *testing.T) {
	r := Registry()
	paths := []struct {
		path string
		want string
	}{
		{"torvalds", "url.github.profile"},
		{"torvalds/", "url.github.profile"},
		{"torvalds?tab=repositories", "url.github.profile"},
		{"torvalds/linux", "url.github.repo"},
		{"torvalds/linux/", "url.github.repo"},
		{"torvalds/linux/issues/42", "url.github.issue"},
		{"torvalds/linux/pull/1234", "url.github.pr"},
		{"cli/cli/releases", "url.github.release"},
		{"cli/cli/releases/tag/v2.0.0", "url.github.release"},
	}
	prefixes := []string{
		"https://github.com/",
		"http://github.com/",
		"HTTP://GitHub.com/",
		"HTTPS://GITHUB.COM/",
		"https://www.github.com/",
		"http://WWW.GitHub.com/",
	}
	for _, p := range prefixes {
		for _, tt := range paths {
			src := p + tt.path
			t.Run(src, func(t *testing.T) {
				if got := r.SelectPipeline(src, ""); got != tt.want {
					t.Errorf("SelectPipeline(%q) = %q, want %q", src, got, tt.want)
				}
			})
		}
	}
}
