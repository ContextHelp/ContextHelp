package steps

import "github.com/ideacrafterslabs/ctxt/internal/pipeline"

// The steps a capture preview may run (pipeline.PreviewSafe). The
// fetchers dial through the safefetch guard (the GitHub client reaches
// the configured API host only), read under fetch.max_response_bytes and
// log the host only under safefetch.WithHostOnlyLogs; the rest parse in
// process and touch neither the network, a model nor the store.
var (
	_ pipeline.PreviewSafe = (*URLFetcher)(nil)
	_ pipeline.PreviewSafe = (*FeedFetcher)(nil)
	_ pipeline.PreviewSafe = (*GitHubRepoFetcher)(nil)
	_ pipeline.PreviewSafe = (*ContentTypeRouter)(nil)
	_ pipeline.PreviewSafe = (*HTMLCleaner)(nil)
	_ pipeline.PreviewSafe = (*TypeDetector)(nil)
	_ pipeline.PreviewSafe = (*TextCleaner)(nil)
	_ pipeline.PreviewSafe = (*GitHubRepoMapper)(nil)
	_ pipeline.PreviewSafe = (*FeedParser)(nil)
)

func (*URLFetcher) PreviewSafe()        {}
func (*FeedFetcher) PreviewSafe()       {}
func (*GitHubRepoFetcher) PreviewSafe() {}
func (*ContentTypeRouter) PreviewSafe() {}
func (*HTMLCleaner) PreviewSafe()       {}
func (*TypeDetector) PreviewSafe()      {}
func (*TextCleaner) PreviewSafe()       {}
func (*GitHubRepoMapper) PreviewSafe()  {}
func (*FeedParser) PreviewSafe()        {}
