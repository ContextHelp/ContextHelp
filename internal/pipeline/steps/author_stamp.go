package steps

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/pagemeta/authors"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// stampAuthors extracts the authors of an HTML page the step already
// fetched; nothing is fetched here. A non-HTML body or a page without an
// author leaves the metadata untouched.
func stampAuthors(draft *storage.KnowledgeObject, pageURL, contentType string, body []byte) {
	if !strings.Contains(strings.ToLower(contentType), "html") {
		return
	}
	found := authors.Extract(pageURL, body)
	if len(found) == 0 {
		return
	}
	if draft.Metadata == nil {
		draft.Metadata = map[string]any{}
	}
	draft.Metadata[storage.MetadataAuthors] = authorMaps(found)
}

func authorMaps(as []authors.Author) []map[string]any {
	out := make([]map[string]any, 0, len(as))
	for _, a := range as {
		out = append(out, map[string]any{
			"name": a.Name, "handle": a.Handle, "profile_url": a.ProfileURL, "platform": a.Platform,
		})
	}
	return out
}

func authorsFromMaps(ms []map[string]any) []authors.Author {
	out := make([]authors.Author, 0, len(ms))
	for _, m := range ms {
		a := authors.Author{}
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
	draft.Metadata["ibr_head"] = allowlistHead(head)
	h := authors.Head{Meta: head.Meta, Link: head.Link}
	for _, j := range head.JSONLD {
		h.JSONLD = append(h.JSONLD, authors.HeadJSONLD{Text: j.Text})
	}
	fromHead := authors.FromHead(pageURL, h)
	if len(fromHead) == 0 {
		return
	}
	merged := fromHead
	if existing, ok := draft.Metadata[storage.MetadataAuthors].([]map[string]any); ok {
		merged = append(merged, authorsFromMaps(existing)...)
	}
	draft.Metadata[storage.MetadataAuthors] = authorMaps(authors.Merge(merged))
}

// allowlistHead keeps only the head entries author extraction can use:
// author, article:*, og:*, twitter:*, citation_*, profile:* metas, the
// GitHub owner meta, rel=author and canonical links, and JSON-LD. A page's
// session and request tokens (visitor-hmac, nonces, request ids, the
// viewer's login, octolytics ids, csrf) are dropped, not stored.
func allowlistHead(h *browser.Head) *browser.Head {
	out := &browser.Head{URL: h.URL, Title: h.Title, JSONLD: h.JSONLD, Truncated: h.Truncated}
	for _, m := range h.Meta {
		key := strings.ToLower(firstOf(m["name"], m["property"]))
		if headMetaAllowed(key) {
			out.Meta = append(out.Meta, m)
		}
	}
	for _, l := range h.Link {
		if relHas(l["rel"], "author") || relHas(l["rel"], "canonical") {
			out.Link = append(out.Link, l)
		}
	}
	return out
}

func headMetaAllowed(key string) bool {
	switch key {
	case "author", "octolytics-dimension-user_login":
		return true
	}
	for _, prefix := range []string{"article:", "og:", "twitter:", "citation_", "profile:"} {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func firstOf(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// relHas reports whether the rel attribute (a space-separated token list,
// case-insensitive) holds token.
func relHas(rel, token string) bool {
	for _, f := range strings.Fields(strings.ToLower(rel)) {
		if f == token {
			return true
		}
	}
	return false
}
