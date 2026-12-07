// Package consolidate builds the knowledge set of a query (ADR-087
// section 4): the statements every related object makes, in every
// language, deduplicated, with the conflicts between them kept whole,
// ranked and bounded. It runs no model; the caller supplies the seed
// (the hybrid search's top objects) and the stores it reads through, so
// what a viewer cannot see never enters the set.
package consolidate

import (
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Coverage says what the statements of a set rest on.
const (
	// CoverageClaims: every statement is a claim stored with its quote.
	CoverageClaims = "claims"
	// CoverageObjectsOnly: no claim was available; the statements are
	// passages of the objects themselves.
	CoverageObjectsOnly = "objects_only"
	// CoverageMixed: some statements are claims, some are passages of
	// objects that have none.
	CoverageMixed = "mixed"
)

// Link coverage: how far the claim links reach over the set's claims.
const (
	LinkCoverageFull    = "full"
	LinkCoveragePartial = "partial"
	LinkCoverageNone    = "none"
)

// The claim link types the expansion reads (ADR-087 section 3). They
// are the edge types of the claim linker; the inverses are stored too
// and read as the link they invert.
const (
	LinkDuplicates     = "duplicates"
	LinkComplements    = "complements"
	LinkSupersedes     = "supersedes"
	LinkSupersededBy   = "superseded-by"
	LinkContradicts    = "contradicts"
	LinkContradictedBy = "contradicted-by"
)

// edgeJudged is the marker edge of the claim linker: a pair it judged
// unrelated. It records that the linker looked, and links nothing.
const edgeJudged = "judged"

// EdgeEndpointClaim is the from/to type of a claim link's ends.
const EdgeEndpointClaim = "claim"

// Truncation reasons reported in Coverage.TruncatedBy.
const (
	TruncCandidates = "candidates"
	TruncStatements = "statements"
	TruncPerObject  = "per_object"
	TruncEvidence   = "evidence"
)

// Thread kinds.
const (
	ThreadConflict = "conflict"
	ThreadUpdate   = "update"
)

// Statement roles inside an update thread.
const (
	RoleCurrent    = "current"
	RoleSuperseded = "superseded"
)

// Limits bound a knowledge set. A zero field takes its default.
type Limits struct {
	Seed          int
	QueryEntities int
	Entities      int
	HubFraction   float64
	Candidates    int
	Statements    int
	Evidence      int
	PerObject     int
}

// WithDefaults fills the zero fields with the ADR's starting values.
func (l Limits) WithDefaults() Limits {
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&l.Seed, 20)
	def(&l.QueryEntities, 5)
	def(&l.Entities, 8)
	def(&l.Candidates, 400)
	def(&l.Statements, 60)
	def(&l.Evidence, 3)
	def(&l.PerObject, 5)
	if l.HubFraction <= 0 || l.HubFraction > 1 {
		l.HubFraction = 0.20
	}
	return l
}

// EntityPageType is the type of the objects that render an entity's page.
// They are derived from the knowledge, not part of it: they never seed a
// set, supply passages, or count toward the size of the corpus.
const EntityPageType = "entity_page"

// hubFloor is the fewest objects an entity must be mentioned by to be a
// hub: in a corpus of a handful of objects every entity would be 20%.
const hubFloor = 5

// SeedObject is one object of the hybrid search's top, with the score
// the search ranked it by.
type SeedObject struct {
	Object *storage.KnowledgeObject
	Score  float64
	// BothLegs is true when the full-text and the vector leg both
	// returned the object: the two readings of the query agree on it.
	BothLegs bool
}

// Deps are the stores a set is read through: the viewer's own, so a hidden
// object, claim, label or link never reaches the set.
type Deps struct {
	Objects  storage.ObjectStore
	Entities storage.EntityStore
	Edges    storage.EdgeStore
	// Corpus is how many objects the knowledge holds, entity pages
	// excluded: the base of the hub share. Zero counts them here.
	Corpus int
	// Entitled is whether the viewer may see entities. Without it no
	// entity is linked or expanded and the set is objects_only.
	Entitled bool
	// Restricted is whether the viewer is not the owner: objects that
	// carry content classes and claims on classed nodes are left out.
	Restricted bool
}

// Input is one consolidation.
type Input struct {
	Query string
	// Language is the output language (a doclang code): entity labels
	// are shown in it and a statement in it is preferred as the
	// representative of its duplicates.
	Language string
	Seed     []SeedObject
	// Linked are the entities the query names (LinkQuery).
	Linked []QueryEntity
	// AllowedObjects, when non-nil, strictly restricts the knowledge set
	// (seeds, entity expansion, 1-hop claim links, and fallback passages)
	// to objects whose IDs are true in this map. A nil map leaves the
	// consolidation unscoped; a non-nil empty map yields an empty set.
	AllowedObjects map[string]bool
	// Cursor continues an earlier page of the same query.
	Cursor string
	Limits Limits
}

// QueryEntity is an entity the query names: the canonical entity, the
// slugs claim_index may carry for it (itself and what was merged into
// it) and the labels the viewer sees.
type QueryEntity struct {
	Slug      string                `json:"slug"`
	Namespace string                `json:"namespace,omitempty"`
	Members   []string              `json:"-"`
	Matched   string                `json:"matched,omitempty"`
	Labels    []storage.EntityLabel `json:"-"`
}

// KnowledgeSet is the result of a consolidation.
type KnowledgeSet struct {
	Query    string `json:"query"`
	Language string `json:"language"`
	// Entities are the entities the set was expanded from, query-linked
	// first.
	Entities    []EntityRef  `json:"entities"`
	Statements  []Statement  `json:"statements"`
	Threads     []Thread     `json:"threads,omitempty"`
	Facets      Facets       `json:"facets"`
	Coverage    Coverage     `json:"coverage"`
	Next        string       `json:"next,omitempty"`
	Translation *Translation `json:"translation,omitempty"`
}

// EntityRef is an entity of the set, labelled for the output language.
type EntityRef struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	// Linked is true for an entity the query names.
	Linked bool `json:"linked,omitempty"`
	// Objects is how many objects mention it; Hub is true when that is
	// more than the hub fraction of all objects, so it is not expanded.
	Objects int  `json:"objects"`
	Hub     bool `json:"hub,omitempty"`
}

// Statement is one proposition with every source that states it.
type Statement struct {
	ID string `json:"id"`
	// Text is the proposition in the language of its passage.
	Text string `json:"text"`
	Lang string `json:"lang,omitempty"`
	Kind string `json:"kind,omitempty"`
	AsOf string `json:"as_of,omitempty"`
	// Entities are the slugs it is about.
	Entities []string `json:"entities,omitempty"`
	// Evidence are the sources, best first, at most Limits.Evidence;
	// MoreEvidence counts the rest.
	Evidence     []Evidence `json:"evidence"`
	MoreEvidence int        `json:"more_evidence,omitempty"`
	// Basis is claims or objects_only: what the statement rests on.
	Basis string `json:"basis"`
	// OnTopic is true when the statement's first source is an object the
	// query is about: one that mentions an entity the query names. A
	// writer that must choose reads these first.
	OnTopic bool `json:"on_topic,omitempty"`
	// Thread is the thread the statement belongs to, when it is in one.
	Thread string `json:"thread,omitempty"`
	// Role is current or superseded inside an update thread.
	Role  string  `json:"role,omitempty"`
	Score float64 `json:"score"`
	// TextMain is the proposition in the output language, when asked
	// for and a translator ran.
	TextMain string `json:"text_main,omitempty"`
}

// Evidence is one source of a statement: the passage, verbatim, where it
// sits in its object, and in what language.
type Evidence struct {
	ObjectID string `json:"object_id"`
	// ClaimID is the claim node, empty for a passage of an object that
	// has no claim.
	ClaimID    string `json:"claim_id,omitempty"`
	Quote      string `json:"quote"`
	QuoteStart int    `json:"quote_start"`
	QuoteEnd   int    `json:"quote_end"`
	// Context is the sentence of the object's text that holds the quote,
	// verbatim, when the claim quotes a part of it (a clause, a figure);
	// ContextStart and ContextEnd are its offsets, in characters. A writer
	// prints the sentence: a clause alone does not say what it is about.
	Context      string `json:"context,omitempty"`
	ContextStart int    `json:"context_start,omitempty"`
	ContextEnd   int    `json:"context_end,omitempty"`
	Lang         string `json:"lang,omitempty"`
	AsOf         string `json:"as_of,omitempty"`
	Title        string `json:"title,omitempty"`
	// StartMS, EndMS, and Timestamp anchor quotes from timed transcripts
	// to playback offsets ([MM:SS] or [HH:MM:SS]). Untimed text objects
	// leave them unset.
	StartMS   *int64 `json:"start_ms,omitempty"`
	EndMS     *int64 `json:"end_ms,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

// Thread is statements that conflict or replace one another, returned
// whole or not at all.
type Thread struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Statements are the IDs, the current one first for an update
	// thread, otherwise by date.
	Statements []string     `json:"statements"`
	Links      []ThreadLink `json:"links"`
	Dates      []string     `json:"dates,omitempty"`
}

// ThreadLink is one link of a thread. For supersedes From is the newer
// statement.
type ThreadLink struct {
	From string `json:"from"`
	To   string `json:"to"`
	Type string `json:"type"`
}

// Facets count the whole set, before the page bounds.
type Facets struct {
	Entities  map[string]int `json:"entities,omitempty"`
	Languages map[string]int `json:"languages,omitempty"`
	Years     map[string]int `json:"years,omitempty"`
}

// Coverage reports what the set reaches and what it left out; a bound
// never cuts silently.
type Coverage struct {
	// Basis is claims, objects_only or mixed.
	Basis string `json:"basis"`
	// Totals of the whole set, before the page bounds.
	Objects    int            `json:"objects"`
	Claims     int            `json:"claims"`
	Statements int            `json:"statements"`
	Languages  map[string]int `json:"languages,omitempty"`
	// Returned is the statements of this page.
	Returned  int  `json:"returned"`
	Truncated bool `json:"truncated"`
	// TruncatedBy names the bounds that cut (Trunc*).
	TruncatedBy []string `json:"truncated_by,omitempty"`
	// LinkCoverage is full, partial or none: whether claim links reach
	// the set's claims. Without it conflicts and duplicates across
	// sources are not detected.
	LinkCoverage string `json:"link_coverage"`
	// ClaimsTruncatedObjects counts objects whose claim layer was cut by
	// an extraction cap.
	ClaimsTruncatedObjects int `json:"claims_truncated_objects"`
	// ObjectsOnly counts objects that contribute passages, not claims.
	ObjectsOnly int `json:"objects_only"`
	// Seed is how many objects seeded the set; HubSkipped lists entities
	// not expanded because too many objects mention them.
	Seed       int      `json:"seed"`
	HubSkipped []string `json:"hub_skipped,omitempty"`
	// ThreadOverflow counts statements a page carries beyond its bound
	// only because their thread may not be split.
	ThreadOverflow int `json:"thread_overflow,omitempty"`
}

// Translation reports whether the statements were translated into the
// output language (ADR-087 section 4): a skipped translation is stated,
// never silent.
type Translation struct {
	Status string `json:"status"`
	Notice string `json:"notice,omitempty"`
}

// Translation statuses.
const (
	TranslationOK = "ok"
	// TranslationPartial: some statements are translated and the notice
	// says which are not and why.
	TranslationPartial     = "partial"
	TranslationUnavailable = "unavailable"
)
