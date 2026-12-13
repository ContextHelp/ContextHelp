package service

import (
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/pkg/taxonomy"
)

// detectPipeline picks the pipeline for content captured from source when
// the caller named none.
//
// The two signals never cross: URL patterns and extension rules read the
// source, so a note that merely ends in "main.go" stays text; length and
// structure rules read the content, so a .txt or .log file, or text under a
// capture label ("argument", "stdin", "file", ...), routes by what it holds.
//
// Text under a URL source is content the caller already has (a browser
// capture, say): it routes by its shape alone, since a url.* pipeline would
// refetch the source and overwrite it. A URL that is itself the content
// still routes by the URL.
func (s *Service) detectPipeline(source, contentType, content string) string {
	if contentType == taxonomy.TypeText && isHTTPURL(source) && !isHTTPURL(content) {
		source = ""
	}
	return s.Pipes.Detect(pipeline.DetectInput{
		Source:      source,
		ContentType: contentType,
		Content:     content,
	})
}
