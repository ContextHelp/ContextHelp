package projection

import (
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pii"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SearchableText is a structured type's masked projection (ADR-080 §7,
// decision D21): the text built from its searchable minimum fields
// only, which is what a restricted viewer's FTS and vector search match
// on. It returns ok false for an object it does not render, in which
// case the masked projection is the body with every classed part
// removed.
type SearchableText func(ko *storage.KnowledgeObject) (text string, ok bool)

// searchableTexts holds one renderer per structured object type.
var searchableTexts = map[string]SearchableText{}

// RegisterSearchableText installs the masked projection of type typ.
// Structured types register themselves at init; a second registration
// of a type replaces the first.
func RegisterSearchableText(typ string, fn SearchableText) {
	searchableTexts[typ] = fn
}

// maskedParts is the masked projection of a graph-canonical object: the
// indexed parts (summaries and sections) minus the nodes that carry a
// class. withheld reports whether any node was dropped; when none was,
// the masked projection is the raw one and callers reuse it.
func maskedParts(ko *storage.KnowledgeObject) (parts segments, withheld bool) {
	parts.owner = ko
	for _, n := range representation.Ordered(ko.Graph) {
		if len(storage.NodeClasses(n)) > 0 {
			withheld = true
			continue
		}
		parts.add(n.Content)
	}
	return parts, withheld
}

// masked fills the masked fields of p for ko: a registered structured
// type's searchable text; otherwise the graph parts without classed
// nodes when a node was withheld; otherwise the raw projection, since
// nothing was withheld. A graph whose only indexed parts are classed
// yields an empty masked projection, never the flat body: that body may
// repeat what the class withholds. Then every PII value (internal/pii)
// in it is replaced by its category (maskPII).
func masked(ko *storage.KnowledgeObject, p *storage.IndexProjection) {
	p.MaskedFTSBody, p.MaskedEmbeddingText = maskedText(ko, p)
	maskPII(p)
}

// maskedText returns the masked FTS body and embedding text of ko
// before PII masking.
func maskedText(ko *storage.KnowledgeObject, p *storage.IndexProjection) (string, string) {
	if fn, ok := searchableTexts[ko.Type]; ok {
		if text, ok := fn(ko); ok {
			return text, text
		}
	}
	if ko.Graph != nil && len(ko.Graph.Nodes) > 0 {
		if parts, withheld := maskedParts(ko); withheld {
			return strings.Join(parts.list, " "), strings.Join(parts.list, "\n")
		}
	}
	return p.FTSBody, p.EmbeddingText
}

// RemaskIndex returns the masked fields of an index whose masked FTS
// body is body, as stored before PII masking: the body with every PII
// value replaced by its category and the values in MaskedPII. A body
// already masked comes back unchanged. The storage migrations use it to
// bring stored masked bodies to the current projection without the
// objects themselves.
func RemaskIndex(body string) storage.IndexProjection {
	p := storage.IndexProjection{MaskedFTSBody: body}
	maskPII(&p)
	return p
}

// maskPII replaces every email, phone number and IP address in p's
// masked FTS body and embedding text by its category ("[email]"), so a
// masked value is no search term of the masked index (ADR-080 §7), and
// keeps the FTS body's values in MaskedPII, per category: a viewer whose
// policy leaves a category unmasked matches them there.
func maskPII(p *storage.IndexProjection) {
	body, values := pii.Split(p.MaskedFTSBody)
	p.MaskedFTSBody = body
	p.MaskedEmbeddingText, _ = pii.Split(p.MaskedEmbeddingText)
	p.MaskedPII = nil
	for c, vs := range values {
		if p.MaskedPII == nil {
			p.MaskedPII = make(map[string]string, len(values))
		}
		p.MaskedPII[c] = strings.Join(vs, " ")
	}
}

// MaskedEmbeddingText returns the text ingest embeds as the masked
// variant for ko: ProjectIndex's MaskedEmbeddingText with the body
// taken from BodyText, as EmbeddingText does for the raw variant. ko is
// not modified.
func MaskedEmbeddingText(ko *storage.KnowledgeObject) string {
	if ko == nil {
		return ""
	}
	if ko.TextContent != "" || ko.RawContent == "" {
		return ProjectIndex(ko).MaskedEmbeddingText
	}
	defaulted := *ko
	defaulted.TextContent = BodyText(ko)
	return ProjectIndex(&defaulted).MaskedEmbeddingText
}
