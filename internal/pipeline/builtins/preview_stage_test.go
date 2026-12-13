package builtins

import (
	"reflect"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
)

// The preview stage of each built-in pipeline that fetches a URL: only
// steps marked preview-safe run, ending before the first model call,
// browser fetch, provider-backed extractor or step that enqueues.
func TestFetchStage_BuiltinPipelines(t *testing.T) {
	// The browser client is never called: building the pipelines needs it.
	reg, err := ConfiguredRegistryWithOpts(BuildOpts{BrowserClient: browser.NewClient("http://127.0.0.1:1", "")})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		pipeline  string
		wantSteps []string
		wantFetch string
	}{
		{"url.generic", []string{"url_fetcher", "content_type_router", "html_cleaner", "typedetect"}, "url_fetcher"},
		{"url.repo", []string{"url_fetcher", "html_cleaner", "typedetect", "text_cleaner"}, "url_fetcher"},
		{"url.github.repo", []string{"github_repo_fetcher", "github_repo_mapper"}, "github_repo_fetcher"},
		{"feed.sync", []string{"feed_fetcher", "feed_parser"}, "feed_fetcher"},
		// Browser fetchers hand the URL to another process and may call a
		// model: nothing to preview.
		{"url.authenticated", nil, ""},
		{"url.interactive", nil, ""},
		{"dropbox.sync", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.pipeline, func(t *testing.T) {
			p, err := reg.Get(tc.pipeline)
			if err != nil {
				t.Fatal(err)
			}
			stage, fetch := pipeline.FetchStage(p)
			var got []string
			if stage != nil {
				for _, s := range stage.Steps {
					got = append(got, s.Name())
				}
			}
			if !reflect.DeepEqual(got, tc.wantSteps) || fetch != tc.wantFetch {
				t.Errorf("stage = %v %q, want %v %q", got, fetch, tc.wantSteps, tc.wantFetch)
			}
		})
	}
}
