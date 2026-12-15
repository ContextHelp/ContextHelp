package steps

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MetadataAuthors is the draft metadata key under which the fetch steps
// record the authors extracted from the page they fetched (a list of
// {name, handle, profile_url, platform}). Lateral discovery reads it back
// from the ingested event; absence means the page named no author.
const MetadataAuthors = "authors"

// stampAuthors extracts the authors of an HTML page the step already
// fetched; nothing is fetched here. A non-HTML body or a page without an
// author leaves the metadata untouched.
func stampAuthors(draft *storage.KnowledgeObject, pageURL, contentType string, body []byte) {
	if !strings.Contains(strings.ToLower(contentType), "html") {
		return
	}
	found := authorx.Extract(pageURL, body)
	if len(found) == 0 {
		return
	}
	out := make([]map[string]any, 0, len(found))
	for _, a := range found {
		out = append(out, map[string]any{
			"name": a.Name, "handle": a.Handle, "profile_url": a.ProfileURL, "platform": a.Platform,
		})
	}
	if draft.Metadata == nil {
		draft.Metadata = map[string]any{}
	}
	draft.Metadata[MetadataAuthors] = out
}
