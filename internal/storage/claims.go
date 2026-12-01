package storage

import (
	"sort"
	"strings"
)

// NodeTypeClaim is the graph node type of a claim: one atomic statement
// quoted from the passage of its object that states it (ADR-087 section 3).
// The node's ID is <objectID>/claim/<n>; its Label is the proposition in the
// passage's language and its Content the verbatim quote.
const NodeTypeClaim = "claim"

// Keys of a claim node's Metadata.
const (
	// ClaimMetaQuoteStart and ClaimMetaQuoteEnd are the character (rune)
	// offsets of the quote in the object's RawContent, end exclusive.
	// Code computes them by locating the quote; a model never supplies them.
	ClaimMetaQuoteStart = "quote_start"
	ClaimMetaQuoteEnd   = "quote_end"
	// ClaimMetaLang is the language of the passage (a doclang code, or
	// und when nothing names it).
	ClaimMetaLang = "lang"
	// ClaimMetaKind is one of ClaimKinds.
	ClaimMetaKind = "kind"
	// ClaimMetaAsOf is the date the statement holds, as YYYY, YYYY-MM or
	// YYYY-MM-DD; absent when none is known. ClaimMetaAsOfBasis says where
	// it came from (one of ClaimBasis*).
	ClaimMetaAsOf      = "as_of"
	ClaimMetaAsOfBasis = "as_of_basis"
	// ClaimMetaStableKey is the hash of the normalised quote: it names
	// the statement across re-derivations of the object.
	ClaimMetaStableKey = "stable_key"
	// ClaimMetaConfidence is the extractor's own confidence, 0..1.
	// Informational.
	ClaimMetaConfidence = "confidence"
)

// Kinds of claim.
const (
	ClaimKindFact         = "fact"
	ClaimKindEvent        = "event"
	ClaimKindDecision     = "decision"
	ClaimKindOpenQuestion = "open_question"
	ClaimKindCommitment   = "commitment"
)

// ClaimKinds lists the kinds of claim.
var ClaimKinds = []string{ClaimKindFact, ClaimKindEvent, ClaimKindDecision, ClaimKindOpenQuestion, ClaimKindCommitment}

// Where a claim's as_of date came from.
const (
	// ClaimBasisExplicit: a date written in the passage.
	ClaimBasisExplicit = "explicit"
	// ClaimBasisObject: the date of the object (its own publication or
	// document date).
	ClaimBasisObject = "object"
	// ClaimBasisCapture: the time the object was captured.
	ClaimBasisCapture = "capture"
)

// Keys of KnowledgeObject.Metadata the claim extractor writes.
const (
	// MetaClaimsTruncated is true when a cap cut the claim layer short:
	// the object has text no window read, or claims no slot held.
	MetaClaimsTruncated = "claims_truncated"
	// MetaClaimsCappedBy says which cap cut it: ClaimCapWindows or
	// ClaimCapClaims.
	MetaClaimsCappedBy = "claims_capped_by"
)

// Keys of KnowledgeObject.Metadata the claim linker writes (ADR-087
// section 3).
const (
	// MetaLinkTruncated is true when a bound (pairs or model calls per
	// object) left candidate pairs of the object's claims unjudged.
	// MetaLinkPairsLeft is how many pairs the cut left.
	MetaLinkTruncated = "link_truncated"
	// MetaClaimsLinked is true when a whole claim-link run (no bound cut
	// it) has judged the object's claims against every candidate there was
	// when it ran. Pairs with a later object are judged by that object's
	// run, so a set whose objects all carry it has had every pair judged.
	MetaClaimsLinked  = "claims_linked"
	MetaLinkPairsLeft = "link_pairs_left"
)

// The caps a truncated claim layer names.
const (
	ClaimCapWindows = "windows"
	ClaimCapClaims  = "claims"
)

// Claim is a claim node read back: the statement, the quote that anchors
// it, where the quote sits in the object's text and what it is about.
type Claim struct {
	// ID is the node ID, <objectID>/claim/<n>.
	ID       string `json:"claim_id"`
	ObjectID string `json:"object_id"`
	// Proposition is the statement in the language of its passage.
	Proposition string `json:"proposition"`
	// Quote is the verbatim text of the object the statement rests on.
	Quote      string  `json:"quote"`
	QuoteStart int     `json:"quote_start"`
	QuoteEnd   int     `json:"quote_end"`
	Lang       string  `json:"lang,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	AsOf       string  `json:"as_of,omitempty"`
	AsOfBasis  string  `json:"as_of_basis,omitempty"`
	StableKey  string  `json:"stable_key,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
	// Entities are the slugs of the entities the claim is about.
	Entities []string `json:"entities,omitempty"`
}

// Verify reports whether the quote is the text of source between the
// claim's offsets: the invariant every stored claim keeps.
func (c Claim) Verify(source string) bool {
	q, ok := QuoteAt(source, c.QuoteStart, c.QuoteEnd)
	return ok && q == c.Quote && q != ""
}

// QuoteAt is the text of source between the character (rune) offsets
// start and end (end exclusive); ok is false when they are not a range of
// source.
func QuoteAt(source string, start, end int) (string, bool) {
	if start < 0 || end <= start {
		return "", false
	}
	r := []rune(source)
	if end > len(r) {
		return "", false
	}
	return string(r[start:end]), true
}

// ClaimOf reads the claim a claim node of g holds, with the entities its
// references edges name; ok is false for a node that is not a claim.
func (g *ObjectGraph) ClaimOf(n GraphNode) (Claim, bool) {
	if n.NodeType != NodeTypeClaim {
		return Claim{}, false
	}
	c := Claim{
		ID: n.ID, Proposition: n.Label, Quote: n.Content,
		QuoteStart: metaInt(n.Metadata, ClaimMetaQuoteStart),
		QuoteEnd:   metaInt(n.Metadata, ClaimMetaQuoteEnd),
		Lang:       metaString(n.Metadata, ClaimMetaLang),
		Kind:       metaString(n.Metadata, ClaimMetaKind),
		AsOf:       metaString(n.Metadata, ClaimMetaAsOf),
		AsOfBasis:  metaString(n.Metadata, ClaimMetaAsOfBasis),
		StableKey:  metaString(n.Metadata, ClaimMetaStableKey),
	}
	if f, ok := n.Metadata[ClaimMetaConfidence].(float64); ok {
		c.Confidence = f
	}
	if ref, err := ParseNodeID(n.ID); err == nil {
		c.ObjectID = ref.ObjectID
	}
	seen := map[string]bool{}
	for _, e := range g.Edges {
		if e.FromID != n.ID || e.EdgeType != EdgeTypeReferences {
			continue
		}
		slug := MentionTargetSlug(e.ToID)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		c.Entities = append(c.Entities, slug)
	}
	sort.Strings(c.Entities)
	return c, true
}

// Claims are the claims of the object, in node order; nil for an object
// without a graph or without claims.
func (o *KnowledgeObject) Claims() []Claim {
	if o == nil || o.Graph == nil {
		return nil
	}
	var out []Claim
	for _, n := range o.Graph.Nodes {
		if c, ok := o.Graph.ClaimOf(n); ok {
			c.ObjectID = o.ID
			out = append(out, c)
		}
	}
	return out
}

// ClaimIndexRow is one row of claim_index, the derived table that makes
// claims queryable across objects. It names a claim, the object that holds
// it and one entity it is about ("" for a claim about none); it holds no
// claim text, only the hash of the quote.
type ClaimIndexRow struct {
	ClaimID    string
	ObjectID   string
	EntitySlug string
	Lang       string
	AsOf       string
	QuoteHash  string
}

// ClaimIndexRows is the claim_index content of obj: one row per claim and
// entity, or one with no entity for a claim about none. The stores write
// it with the object, as the edges table is written for mentions; it is
// rebuilt from the graph, never edited.
func ClaimIndexRows(obj *KnowledgeObject) []ClaimIndexRow {
	var rows []ClaimIndexRow
	for _, c := range obj.Claims() {
		ents := c.Entities
		if len(ents) == 0 {
			ents = []string{""}
		}
		for _, slug := range ents {
			rows = append(rows, ClaimIndexRow{
				ClaimID: c.ID, ObjectID: obj.ID, EntitySlug: slug,
				Lang: c.Lang, AsOf: c.AsOf, QuoteHash: c.StableKey,
			})
		}
	}
	return rows
}

// IsClaimNode reports whether n is a claim node.
func IsClaimNode(n GraphNode) bool { return n.NodeType == NodeTypeClaim }

func metaString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

// metaInt reads a number out of metadata, as it holds after a JSON round
// trip (float64) or before one (int).
func metaInt(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

// NodeIndexContent is the content of n that object_nodes, the node index
// beside the graph, holds. A claim's quote lives only in the object's
// graph, which encryption at rest and visibility rules already cover; the
// index never carries it (ADR-087 section 3).
func NodeIndexContent(n GraphNode) string {
	if n.NodeType == NodeTypeClaim {
		return ""
	}
	return n.Content
}

// ClaimView is a claim as a reader gets it: the claim and, when the
// object's text is readable by the caller, whether the quote is the text
// at its offsets.
type ClaimView struct {
	Claim
	// SourceVerified is set when the object's text was readable: true
	// when the quote is that text between the offsets. Absent when the
	// caller sees no text to check it against.
	SourceVerified *bool `json:"source_verified,omitempty"`
}
