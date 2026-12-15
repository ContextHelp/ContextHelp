package steps

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/lateral"
	"github.com/ideacrafterslabs/ctxt/internal/lateral/authorx"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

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
	if draft.Metadata == nil {
		draft.Metadata = map[string]any{}
	}
	draft.Metadata[storage.MetadataAuthors] = authorMaps(found)
}

func authorMaps(as []lateral.Author) []map[string]any {
	out := make([]map[string]any, 0, len(as))
	for _, a := range as {
		out = append(out, map[string]any{
			"name": a.Name, "handle": a.Handle, "profile_url": a.ProfileURL, "platform": a.Platform,
		})
	}
	return out
}

func authorsFromMaps(ms []map[string]any) []lateral.Author {
	out := make([]lateral.Author, 0, len(ms))
	for _, m := range ms {
		a := lateral.Author{}
		a.Name, _ = m["name"].(string)
		a.Handle, _ = m["handle"].(string)
		a.ProfileURL, _ = m["profile_url"].(string)
		a.Platform, _ = m["platform"].(string)
		out = append(out, a)
	}
	return out
}

// stampHeadAuthors keeps the page head ibr returned (draft metadata
// "ibr_head") and adds the authors found in it to the draft's authors,
// ahead of any the extracted content gave. No head, or one the daemon
// could not read, changes nothing.
func stampHeadAuthors(draft *storage.KnowledgeObject, pageURL string, head *browser.Head) {
	if head == nil || head.Error != "" {
		return
	}
	if draft.Metadata == nil {
		draft.Metadata = map[string]any{}
	}
	draft.Metadata["ibr_head"] = head
	h := authorx.Head{Meta: head.Meta, Link: head.Link}
	for _, j := range head.JSONLD {
		h.JSONLD = append(h.JSONLD, authorx.HeadJSONLD{Text: j.Text})
	}
	fromHead := authorx.FromHead(pageURL, h)
	if len(fromHead) == 0 {
		return
	}
	merged := fromHead
	if existing, ok := draft.Metadata[storage.MetadataAuthors].([]map[string]any); ok {
		merged = append(merged, authorsFromMaps(existing)...)
	}
	draft.Metadata[storage.MetadataAuthors] = authorMaps(authorx.Merge(merged))
}
