package storage

import (
	"time"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/tagfilter"
)

// KnowledgeObject is the central data structure representing an ingested piece
// of knowledge. It is the type passed through pipeline steps.
type KnowledgeObject struct {
	ID                 string         `json:"id"`
	Type               string         `json:"type"`
	Subtype            string         `json:"subtype,omitempty"`
	RawContent         string         `json:"raw_content"`
	TextContent        string         `json:"text_content,omitempty"`
	ContentType        string         `json:"content_type,omitempty"`
	Metadata           map[string]any `json:"metadata,omitempty"`
	Summaries          []string       `json:"summaries,omitempty"`
	Sections           []Section      `json:"sections,omitempty"`
	Tags               []Tag          `json:"tags,omitempty"`
	Mentions           []uri.URI      `json:"mentions,omitempty"`
	Decisions          []Decision     `json:"decisions,omitempty"`
	Tasks              []Task         `json:"tasks,omitempty"`
	Vectors            []ObjectVector `json:"-"` // embedding-step output per model; persisted by EmbeddingStore.Put, never serialized
	Unembedded         []string       `json:"-"` // models whose embedding call failed in this run; queued for repair by the writer
	Pipeline           string         `json:"pipeline,omitempty"`
	Source             string         `json:"source,omitempty"`
	RegistryInfluences []string       `json:"registry_influences,omitempty"`
	ContentHash        string         `json:"content_hash,omitempty"`
	SourceKey          string         `json:"source_key,omitempty"` // external dedup key (Slack ts, tweet ID, etc.)
	Status             string         `json:"status,omitempty"`
	InboxNote          string         `json:"inbox_note,omitempty"`
	// Stance is the owner's position on the object; nil is none. Owner-
	// private (see Stance). Create writes it; Update never does: it
	// changes only through ObjectStore.SetStance, which keeps history.
	Stance *Stance `json:"stance,omitempty"`
	// StanceHistory is the object's stance changes, oldest first. Read
	// on demand (ObjectStore.StanceHistory), never written through the
	// object. Owner-private.
	StanceHistory []StanceChange `json:"stance_history,omitempty"`
	// HighlightColor is the colour a highlight is painted in; nil is
	// none. Owner-private, like the stance. Create writes it; Update
	// never does: it changes only through ObjectStore.Patch (and
	// SetHighlightColor, Patch with the colour alone).
	HighlightColor *HighlightColor `json:"highlight_color,omitempty"`
	// Version counts the object's writes: 1 when created, bumped by the
	// store on every write that changes its change order (ChangeSeq). A
	// conditional write (If-Match) compares against it. Read-only:
	// stores ignore it on write.
	Version            int64      `json:"version,omitempty"`
	ReinforcementCount int        `json:"reinforcement_count,omitempty"`
	LastReinforcedAt   *time.Time `json:"last_reinforced_at,omitempty"`
	RemindAt           *time.Time `json:"remind_at,omitempty"`
	RemindedAt         *time.Time `json:"reminded_at,omitempty"`
	// ExpiresAt is an optional UTC timestamp after which the daemon expiry
	// sweeper erases the object (or leaves it whole if ExpiryScope is set), unless
	// an active hold prevents mutation/deletion. Nil means no automatic expiration.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// ExpiryScope optionally describes in natural language which data inside
	// the object should be expired/redacted when ExpiresAt is reached (e.g.
	// "PII and phone numbers" or "raw content, keep summary"). Empty means
	// erase the entire object. Switched off: refused when set
	// (expiry.ErrPartialOff).
	ExpiryScope string `json:"expiry_scope,omitempty"`
	// Encrypted marks objects that carry per-capture field or selective-span
	// encryption (ctxt:enc:v1:... / «ctxt:enc:v1:...»). EncryptScope records
	// the optional natural-language scope applied (empty = whole content).
	Encrypted    bool   `json:"encrypted,omitempty"`
	EncryptScope string `json:"encrypt_scope,omitempty"`
	// DerivationSig records which pipeline and step versions derived the
	// object (pipeline.Signature). Create writes it, Update never touches
	// it; empty means unknown (API-created, federated), never stale.
	DerivationSig string    `json:"-"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
	FTSIndexed    bool      `json:"fts_indexed"`
	ProfileID     string    `json:"profile_id,omitempty"` // owning profile; empty = global
	// SessionID groups objects captured in one work session (ADR-067): an
	// opaque id the ambient daemon cuts client-side. Soft FK, no sessions
	// row is required; empty for non-ambient captures. First capture wins
	// on a content-hash dedup: a reinforcing re-capture never replaces it.
	SessionID string `json:"session_id,omitempty"`
	// Classes are the object's content classes (ADR-080 §3), sorted and
	// unique: set by the class rules at ingest or by hand, read by share
	// policies (exclude_classes) and principal ceilings (deny_classes).
	Classes       []string     `json:"classes,omitempty"`
	AttachmentIDs []string     `json:"attachment_ids,omitempty"`
	Graph         *ObjectGraph `json:"graph,omitempty"`
	// ChangeSeq is the object's position in its store's change order:
	// the store stamps it from a counter on every insert and update, so
	// a later change always has a greater value whatever the object's
	// timestamps say. Read-only — stores ignore it on write — and local
	// to one store, so it never travels on the wire.
	ChangeSeq int64 `json:"-"`
	// BlobContent is the content the externalize step put in the blob
	// store, by blob key, kept on the draft until its row is written:
	// ingest then puts a blob back from it if a concurrent delete of the
	// same key removed it (blob.Ensure). Never persisted or serialized.
	BlobContent map[string]string `json:"-"`
	// BlobKeys are the keys of the blobs the server stored for this
	// object. A blob ref in its content is honored only for these (see
	// ContentRef). Drivers persist them in their own column; never
	// serialized, so no caller or peer can set them.
	BlobKeys []string `json:"-"`
}

// Draft is a KnowledgeObject being progressively enriched (ADR-053).
type Draft = KnowledgeObject

// Section represents a structural section of a knowledge object.
type Section struct {
	Title    string         `json:"title"`
	Content  string         `json:"content"`
	Order    int            `json:"order"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// Tag represents a label attached to a knowledge object.
type Tag struct {
	Label  string  `json:"label"`
	Weight float64 `json:"weight,omitempty"`
	Source string  `json:"source,omitempty"`
}

// Decision represents an extracted decision from content.
type Decision struct {
	Title  string `json:"title"`
	Status string `json:"status"`
	Impact string `json:"impact"`
}

// Task represents an extracted task from content.
type Task struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

// Graph-canonical types (ADR-063).

// GraphNode is a typed node within an object's intra-object graph.
type GraphNode struct {
	ID       string         `json:"id"`              // NewNodeID(objectID, nodeType, ordinal)
	NodeType GraphNodeType  `json:"node_type"`       // NodeType* constant
	Label    string         `json:"label,omitempty"` // human-readable label
	Content  string         `json:"content,omitempty"`
	Order    int            `json:"order"` // ordinal position; zero is valid
	Metadata map[string]any `json:"metadata,omitempty"`
}

// GraphEdge is a directed edge between two nodes within the same object graph.
// Inter-object edges MUST go to the edges table (ADR-049); this is intra-object only.
type GraphEdge struct {
	ID       string         `json:"id"`
	FromID   string         `json:"from_id"`
	ToID     string         `json:"to_id"`
	EdgeType GraphEdgeType  `json:"edge_type"` // EdgeType* constant
	Weight   float64        `json:"weight,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// ObjectGraph holds typed nodes and edges for a single KnowledgeObject.
// Write source of truth for graph-canonical KOs.
type ObjectGraph struct {
	Nodes []GraphNode `json:"nodes,omitempty"`
	Edges []GraphEdge `json:"edges,omitempty"`
	// Stamped marks a graph built while pipeline runs stamped what steps
	// add (ProducedByKey): in it, an unstamped node was not added by a step.
	// A graph without it predates stamping.
	Stamped bool `json:"stamped,omitempty"`
}

// FindNode returns the node with the given ID, or nil.
func (g *ObjectGraph) FindNode(id string) *GraphNode {
	if g == nil {
		return nil
	}
	for i := range g.Nodes {
		if g.Nodes[i].ID == id {
			return &g.Nodes[i]
		}
	}
	return nil
}

// DocumentProjection is a derived human-facing view of a KnowledgeObject.
// Derived by projection.ProjectDocument; not stored directly.
type DocumentProjection struct {
	Title    string    `json:"title,omitempty"`
	Body     string    `json:"body,omitempty"`
	Sections []Section `json:"sections,omitempty"`
}

// IndexProjection is a derived search-index view of a KnowledgeObject.
// Derived by projection.ProjectIndex; not stored directly.
type IndexProjection struct {
	FTSBody string `json:"fts_body,omitempty"`
	// Tags includes weight and source metadata — richer than ADR pseudocode []string.
	Tags          []Tag    `json:"tags,omitempty"`
	Mentions      []string `json:"mentions,omitempty"`
	EmbeddingText string   `json:"embedding_text,omitempty"`
	// MaskedFTSBody and MaskedEmbeddingText are the shadow projection
	// restricted viewers search (ADR-080 §7): a structured type's
	// searchable minimum, otherwise the body with every classed part
	// removed, and in either every email, phone number and IP address
	// replaced by its category ("[email]"). Equal to FTSBody and
	// EmbeddingText when nothing is withheld or replaced.
	MaskedFTSBody       string `json:"masked_fts_body,omitempty"`
	MaskedEmbeddingText string `json:"masked_embedding_text,omitempty"`
	// MaskedPII holds the values replaced in MaskedFTSBody, per category
	// (internal/pii), space-joined: the masked index carries them apart,
	// and a restricted viewer matches only the categories its policies
	// leave unmasked (Scope.SearchablePII).
	MaskedPII map[string]string `json:"masked_pii,omitempty"`
}

// BlobMeta describes metadata for a stored blob.
type BlobMeta struct {
	ContentType string            `json:"content_type"`
	Size        int64             `json:"size"`
	ContentHash string            `json:"content_hash"`
	Filename    string            `json:"filename,omitempty"`
	Properties  map[string]string `json:"properties,omitempty"`
}

// BlobInfo describes a blob in a listing.
type BlobInfo struct {
	Key       string    `json:"key"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ContentStatus indicates how much of an entity's content is locally stored.
// 'full'         — complete definition present; default for locally-authored entities.
// 'thin'         — index-only stub synced from a registry in thin mode (slug/title/namespace only).
// 'pending_pull' — a pull has been requested but not yet completed.
type ContentStatus string

const (
	ContentStatusFull        ContentStatus = "full"
	ContentStatusThin        ContentStatus = "thin"
	ContentStatusPendingPull ContentStatus = "pending_pull"
)

// Entity represents a named entity in the knowledge graph.
type Entity struct {
	Slug          string         `json:"slug"`
	Title         string         `json:"title"`
	Description   string         `json:"description,omitempty"`
	Namespace     string         `json:"namespace,omitempty"`
	Aliases       []string       `json:"aliases,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	ContentStatus ContentStatus  `json:"content_status,omitempty"`
	VersionHash   string         `json:"version_hash,omitempty"`
	RegistryURL   string         `json:"registry_url,omitempty"`
	// IdentityKey is the lateral identity key of an entity that began as a
	// promoted candidate; empty for every other entity. Read-only here:
	// Upsert and UpsertThin never write it, CreateWithIdentityKey (promotion) does.
	IdentityKey string    `json:"identity_key,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// MetadataSittingID is the object metadata key holding the sitting (one
// visit of a page) a capture was taken in: an opaque client id, filterable
// as metadata.sitting_id.
const MetadataSittingID = "sitting_id"

// MetadataPageStub is the object metadata key that marks a stub page
// object: created, empty, for the URL a selection or element was captured
// from when no page object held it, so the captures have a page to be
// part of. A later page capture of the URL fills it in place and the
// mark goes.
const MetadataPageStub = "page_stub"

// MetadataAuthors is the metadata key under which the fetch steps record
// the authors extracted from the page they fetched (a list of {name,
// handle, profile_url, platform}); absent when the page named none.
const MetadataAuthors = "authors"

// EdgeEndpointEntity is the Edge.FromType / Edge.ToType value for an
// endpoint that is an entity rather than an object.
const EdgeEndpointEntity = "entity"

// EdgeEndpointObject is the Edge.FromType / Edge.ToType value for an
// endpoint that is a knowledge object.
const EdgeEndpointObject = "object"

// ObjectStatusActive is the status a KnowledgeObject is created with when it
// carries none, and the status an ObjectFilter with no Status matches.
const ObjectStatusActive = "active"

// ObjectStatusInbox, ObjectStatusRaw and ObjectStatusDiscarded are the other
// statuses an object carries: waiting in the inbox, captured and not yet
// processed, and set aside by its owner.
const (
	ObjectStatusInbox     = "inbox"
	ObjectStatusRaw       = "raw"
	ObjectStatusDiscarded = "discarded"
)

// ObjectStatusAll is the ObjectFilter.Status value that lifts the status
// filter: every status matches.
const ObjectStatusAll = "all"

// FeedStatusActive is the status a Feed is created with when it carries none.
const FeedStatusActive = "active"

// Edge represents a relationship between two nodes in the knowledge graph (ADR-049).
type Edge struct {
	ID        string         `json:"id"`
	FromType  string         `json:"from_type"`
	FromID    string         `json:"from_id"`
	ToType    string         `json:"to_type"`
	ToID      string         `json:"to_id"`
	EdgeType  string         `json:"edge_type"`
	Weight    float64        `json:"weight"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

// FTSMatch is how a full-text search reads its query, fullest first. A
// word is a run without white space.
type FTSMatch int

const (
	// FTSAllTokens requires every token of the query, anywhere.
	FTSAllTokens FTSMatch = iota
	// FTSAllWords requires every word, each one's tokens adjacent and in
	// order.
	FTSAllWords
	// FTSAnyWord requires any one word, its tokens adjacent and in order.
	FTSAnyWord
)

// ObjectFilter specifies criteria for listing knowledge objects.
type ObjectFilter struct {
	Type    string
	Subtype string
	// Tags selects by tag label (internal/tagfilter): one of, or every
	// non-optional one of; the optional ones rank matches higher in List
	// and the searches. The zero Filter selects all.
	Tags      tagfilter.Filter
	Mention   string
	Pipeline  string
	ProfileID string // non-empty → restrict to this profile; empty → no profile scope
	SourceKey string // non-empty → exact match on source_key
	Source    string // non-empty → exact match on source
	// PageSource, when non-empty, keeps the objects of one page by its
	// canonical URL: source equal to it, source_key equal to it, or
	// source_key starting with it plus SelectionKeyMark (a selection's
	// key, whatever tab URL its source kept). LIKE wildcards in it are
	// literal.
	PageSource string
	// IDs, when non-empty, keeps only these objects.
	IDs []string
	// SessionID, when non-empty, keeps one session's objects (ADR-067).
	SessionID string
	// HasAnchor keeps only objects whose metadata carries a text-quote
	// anchor (MetadataAnchor): the highlight captures.
	HasAnchor bool
	// SourceMatch, when non-empty, keeps objects whose source or
	// source_key starts with it, or whose metadata source_type (the
	// adapter) equals it. LIKE wildcards in it are literal.
	SourceMatch string
	// After and Before bound created_at half-open: After <= created < Before.
	After  *time.Time
	Before *time.Time
	// AfterKey, when non-nil, keeps objects strictly after this position
	// in (created_at, id) order: the keyset of the next page of a List
	// sorted by SortCreatedID ascending. List only; second precision on
	// SQLite, as After.
	AfterKey *ObjectPosition
	Limit    int
	Offset   int
	Sort     string // "created_at", "updated_at", "stance", SortCreatedID (see ListOrder)
	Dir      string // "asc", "desc"
	// Status selects one object status: "" means ObjectStatusActive,
	// ObjectStatusAll lifts the filter. See StatusScope.
	Status string // "" → default to "active"; "inbox"; "discarded"; "raw"; "all"

	// Metadata facet filters (US-0407): applied via JSON extraction on the metadata column.
	MetadataType   string     // metadata.type (e.g. "observation", "task")
	MetadataTopic  string     // element in metadata.topics array
	MetadataPerson string     // element in metadata.people array
	MetadataSince  *time.Time // objects with dates_mentioned >= this
	MetadataUntil  *time.Time // dates_mentioned upper bound
	SourceType     string     // metadata.source_type

	// FTSMatch is how FTSSearch reads the query. Only FTSSearch reads it.
	FTSMatch FTSMatch

	// ChangedAfter, when non-nil, keeps objects whose ChangeSeq is
	// greater than it and returns them in ChangeSeq order, ascending, in
	// place of Sort and Dir. With Limit it pages through changes: the
	// next page starts after the last object's ChangeSeq.
	ChangedAfter *int64
}

// StatusScope is the object status f selects, and false when it selects
// every status. An empty Status selects ObjectStatusActive, so a read with
// no status asked for never returns an object that is not active;
// ObjectStatusAll lifts the filter. List, ListBySQL, FTSSearch and
// VectorSearch all apply it, so the status rule is the same on every read
// path and every driver.
func (f ObjectFilter) StatusScope() (string, bool) {
	switch f.Status {
	case "":
		return ObjectStatusActive, true
	case ObjectStatusAll:
		return "", false
	default:
		return f.Status, true
	}
}

// SortsByStance reports whether a List over f orders by the stance.
func (f ObjectFilter) SortsByStance() bool {
	return f.ChangedAfter == nil && f.Sort == SortStance
}

// SortStance is the ObjectFilter.Sort that orders by the stance.
const SortStance = "stance"

// SortCreatedID is the ObjectFilter.Sort that orders by created_at, ties
// broken by id: a total order a keyset (AfterKey) pages through.
const SortCreatedID = "created_id"

// ObjectPosition is an object's place in SortCreatedID order.
type ObjectPosition struct {
	CreatedAt time.Time
	ID        string
}

// stanceRank orders the stances from agree (1) to disagree (5), an
// object without one after them all.
const stanceRank = "CASE stance WHEN 'agree' THEN 1 WHEN 'lean-agree' THEN 2 WHEN 'neutral' THEN 3" +
	" WHEN 'lean-disagree' THEN 4 WHEN 'disagree' THEN 5 ELSE 6 END"

// stanceRankDesc is stanceRank reversed, an object without a stance
// still last.
const stanceRankDesc = "CASE stance WHEN 'disagree' THEN 1 WHEN 'lean-disagree' THEN 2 WHEN 'neutral' THEN 3" +
	" WHEN 'lean-agree' THEN 4 WHEN 'agree' THEN 5 ELSE 6 END"

// ListOrder is the ORDER BY expression (without the keywords) a List over f
// sorts by. ORDER BY cannot take a bind parameter, so the result is only ever
// one of the literals below: Sort and Dir are compared, never interpolated,
// and caller input cannot reach the query text. A ChangedAfter page follows
// change order; Sort "stance" orders agree to disagree (disagree to agree
// with Dir "desc"), objects without a stance last either way, equal
// stances newest first; otherwise created_at (or updated_at), newest
// first unless Dir is "asc".
func (f ObjectFilter) ListOrder() string {
	if f.ChangedAfter != nil {
		return "change_seq ASC"
	}
	if f.Sort == SortStance {
		if f.Dir == "desc" {
			return stanceRankDesc + ", created_at DESC, id ASC"
		}
		return stanceRank + ", created_at DESC, id ASC"
	}
	if f.Sort == SortCreatedID {
		if f.Dir == "asc" {
			return "created_at ASC, id ASC"
		}
		return "created_at DESC, id DESC"
	}
	sortCol := "created_at"
	if f.Sort == "updated_at" {
		sortCol = "updated_at"
	}
	dir := "DESC"
	if f.Dir == "asc" {
		dir = "ASC"
	}
	return sortCol + " " + dir
}

// EntityFilter specifies criteria for listing entities.
type EntityFilter struct {
	Namespace     string
	ContentStatus ContentStatus // if non-empty, filter by content_status
	// Query, when non-empty, keeps entities whose slug, title or any
	// alias contains it, ignoring ASCII case. LIKE metacharacters in it
	// match literally. Applied before Limit and Offset.
	Query string
	// Namespaces, when non-empty, keeps only entities whose namespace is
	// one of these. Applied before Limit and Offset, so a page is filled
	// from the restricted set. Empty means no restriction: a caller that
	// would restrict to no namespace at all must not call List.
	Namespaces []string
	// IdentityKey, when non-empty, keeps only the entity carrying this
	// lateral identity key (at most one).
	IdentityKey string
	Limit       int
	Offset      int
}

// JobStatus represents the state of a job.
type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobRunning   JobStatus = "running"
	JobCompleted JobStatus = "completed"
	JobFailed    JobStatus = "failed"
	JobCancelled JobStatus = "cancelled"
)

// PayloadBase64 is the Job.PayloadEncoding of a payload that is base64 of
// the content. The payload is a TEXT column, which holds neither invalid
// UTF-8 nor NUL, so content that is binary (blobref.NeedsBlob) travels
// encoded; the worker decodes it. The empty encoding is the content itself.
const PayloadBase64 = "base64"

// Job represents an ingestion job.
type Job struct {
	ID      string    `json:"id"`
	Type    string    `json:"type"`
	Status  JobStatus `json:"status"`
	Payload string    `json:"payload"`
	// PayloadEncoding says how Payload encodes the content: "" for the
	// content itself, PayloadBase64 for base64 of binary content.
	PayloadEncoding string     `json:"payload_encoding,omitempty"`
	Pipeline        string     `json:"pipeline"`
	Source          string     `json:"source"`
	ResultID        string     `json:"result_id"`
	Error           string     `json:"error"`
	RetryCount      int        `json:"retry_count"`
	MaxRetries      int        `json:"max_retries"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	CompletedAt     *time.Time `json:"completed_at,omitempty"`
	// ReplayCount counts the replays of the job's idempotency key that
	// re-ran it (failed -> pending, JobStore.Replay). Observability only:
	// nothing caps it or acts on it.
	ReplayCount int `json:"replay_count"`
	// UserMentions are caller-asserted @namespace.slug mentions passed
	// alongside the analyze request (e.g. `ctxt analyze --mentions
	// "@client.acme"`). The pipeline merges these with auto-extracted
	// mentions before writing edges. Stored on disk as a
	// JSON-encoded string array via the user_mentions column.
	UserMentions []string `json:"user_mentions,omitempty"`
	// UserHints are caller-asserted hint strings passed alongside the
	// capture/analyze request (e.g. `ctxt capture --hint research`). The
	// worker pre-populates draft.Tags with Tag{Source:"user"} entries
	// before pipeline execution; the auto-tagger merges with these
	// rather than overwriting. Stored as JSON-encoded string
	// array in the user_hints column.
	UserHints []string `json:"user_hints,omitempty"`
	// UserProfile is the focus-profile slug the operator pinned at
	// capture time (`ctxt capture --profile founder`). The worker
	// pre-populates draft.ProfileID before pipeline execution so the
	// persisted KnowledgeObject is correctly partitioned by profile.
	// Empty string = global / no profile.
	UserProfile string `json:"user_profile,omitempty"`
	// UserNote is a free-form audit string the operator attached to
	// the capture (`ctxt capture --note "client kickoff 2026-Q2"`).
	// The worker pre-populates draft.InboxNote so the note survives
	// pipeline execution and is queryable from the persisted object.
	// InboxNote is the canonical "operator-attached" field
	// on KnowledgeObject; reusing it here keeps a single field name
	// across inbox and pipeline paths.
	UserNote string `json:"user_note,omitempty"`
	// UserStance is the stance the capture carries ("" for none). The
	// worker writes it on the object it creates, and on a re-capture
	// under a stored source key sets it through ObjectStore.SetStance,
	// which keeps the history.
	UserStance Stance `json:"user_stance,omitempty"`
	// UserData is the caller-supplied structured JSON object
	// (`ctxt analyze --data`). The worker stores it on the persisted
	// object as Metadata["data"], namespaced so it cannot collide with
	// the keys steps write. Stored as a JSON-encoded object in the
	// user_data column.
	UserData map[string]any `json:"user_data,omitempty"`
	// UserSourceKey is the caller-supplied stable identity of the source
	// (`ctxt analyze --source-key youtube:<id>`). The worker persists it
	// as KnowledgeObject.SourceKey, so a later submission of the same key
	// updates that object instead of creating another.
	UserSourceKey string `json:"user_source_key,omitempty"`
	// UserExpiresAt is the caller-supplied capture expiry timestamp
	// (`ctxt capture --expires` / `--ttl`). The worker persists it as
	// KnowledgeObject.ExpiresAt.
	UserExpiresAt *time.Time `json:"user_expires_at,omitempty"`
	// UserExpiryScope is the optional natural-language description of what
	// data to expire when UserExpiresAt is reached.
	UserExpiryScope string `json:"user_expiry_scope,omitempty"`
	// UserEncrypt / UserEncryptScope request per-capture encryption on the
	// resulting KnowledgeObject (whole content or natural-language scope).
	UserEncrypt      bool   `json:"user_encrypt,omitempty"`
	UserEncryptScope string `json:"user_encrypt_scope,omitempty"`
	// UserPrincipal is the principal that submitted the job, and
	// UserIdentity the identity it authenticated through (empty when the
	// method names none). The worker runs the job's source-key lookup and
	// update under that principal's viewer, so a submission never reaches
	// an object its principal cannot see. Empty for a job the system
	// submitted (a watcher, the daemon) or the owner, which run
	// unrestricted; JobPrincipalUnresolved for a restricted caller with
	// no principal, which sees nothing.
	UserPrincipal string `json:"user_principal,omitempty"`
	UserIdentity  string `json:"user_identity,omitempty"`
	// UserLLMTimeout is the per-run bound on each model call the job makes
	// (`--llm-timeout`, llm_timeout on the enqueue API). It wins over
	// pipeline overrides and providers.<role>.timeout. Zero (stored NULL)
	// is no override. Held as nanoseconds in the user_llm_timeout column;
	// in JSON it is a Go duration string such as "10m0s".
	UserLLMTimeout CallTimeout `json:"user_llm_timeout,omitempty"`
	// UserAmbient is the ambient-capture context the enqueue client sent
	// (ADR-066/067): source, fingerprint, session id and free-form client
	// metadata. The worker lands it on the draft. Stored as one JSON
	// object in the user_ambient column; nil when none was sent.
	UserAmbient *AmbientContext `json:"user_ambient,omitempty"`
	// IdempotencyKey is the client-generated key for one logical
	// submission. The enqueue surface dedupes on it: a replay carrying
	// a key already present returns the existing job instead of minting
	// a second one, so a submission whose response was lost in transit
	// can be safely retried against the same queue. Empty = no dedupe
	// (legacy callers); enforced unique for non-empty values.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	// UserPartOf is the object the job's result is linked part-of once
	// stored: the object a capture named in attach_to, or the page object
	// of the URL a selection or element was captured from; never a list
	// (UserListOf). The worker writes the part-of edge (and its has-part
	// inverse) when the job completes, while the submitting principal
	// still sees the object, and links nothing when the object is a list.
	// Empty links nothing.
	UserPartOf string `json:"user_part_of,omitempty"`
	// UserListOf is the list object an item capture's result is linked
	// into (contains from the list, contained-in back) once stored: set
	// only by POST /capture/item, the one way a list gains a member.
	// Empty links nothing.
	UserListOf string `json:"user_list_of,omitempty"`
	// UserSittingID is the opaque id of the sitting (one visit of a page)
	// the capture was taken in. The worker stores it as
	// Metadata[MetadataSittingID] on the result. Empty sets nothing.
	UserSittingID string `json:"user_sitting_id,omitempty"`
	// UserAnchor is the text-quote anchor a selection capture carries.
	// The worker stores it as Metadata[MetadataAnchor] on the result.
	// The zero value sets nothing.
	UserAnchor QuoteAnchor `json:"user_anchor,omitzero"`
	// UserElements are an element capture's parts in order (selector and
	// heading, no content). The worker stores them as
	// Metadata[MetadataElements] on the result. Nil sets nothing; an
	// encrypted capture never carries them.
	UserElements ElementRefs `json:"user_elements,omitzero"`
	// RunAfter, when set on a pending job, is the earliest time a worker
	// may claim it: the job waits out a retry delay or a provider's
	// cooldown. Nil is claimable now.
	RunAfter *time.Time `json:"next_attempt_at,omitempty"`
	// AdmissionScope is the admission scope key the job was admitted
	// under (owner, system:<name>, principal:<id>, unresolved), counted
	// toward that scope's pending share. Empty for a job created outside
	// admission (worker fan-out, local maintenance commands).
	AdmissionScope string `json:"-"`
	// DedupKey is the keyed content dedup fingerprint of the submission
	// (an HMAC of the dedup key under a per-process key). Write-only: it
	// is never read back onto a Job, and it is cleared once its window
	// has passed.
	DedupKey string `json:"-"`
	// ResubmitKey is the keyed fingerprint of the submission with its note
	// and hints left out (an HMAC under the same per-process key, in its
	// own domain): an in-window resubmit of the same content finds the
	// earlier job by it. Write-only and cleared with DedupKey. The
	// amendment a resubmit adds to a pending or running job is never read
	// onto a Job either (JobStore.Amendment).
	ResubmitKey string `json:"-"`
	// Claim is the token AcquireNext stamps on the row it claims; a new
	// acquisition mints a new one. Lease calls must present it, so a
	// worker whose job was requeued and claimed again cannot renew or
	// release the new owner's lease. Set only on AcquireNext's result.
	Claim string `json:"-"`
}

// AmbientContext is the ambient-capture envelope that rides on a job from
// the enqueue surface to the worker (ADR-066, ADR-067).
type AmbientContext struct {
	Source      string         `json:"source,omitempty"`
	Fingerprint string         `json:"fingerprint,omitempty"`
	SessionID   string         `json:"session_id,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

// Empty reports whether c carries nothing.
func (c *AmbientContext) Empty() bool {
	return c == nil || (c.Source == "" && c.Fingerprint == "" && c.SessionID == "" && len(c.Metadata) == 0)
}

// PendingCounts counts pending jobs (JobStore.PendingCounts).
type PendingCounts struct {
	// InScope counts those admitted under the scope asked for.
	InScope int
	// Total counts every pending job.
	Total int
	// Waiting counts those whose RunAfter is after now: retries and
	// deferred runs not yet due.
	Waiting int
}

// JobFilter specifies criteria for listing jobs.
type JobFilter struct {
	Status JobStatus
	Type   string
	// SourcePrefix keeps jobs whose source starts with it, literally
	// (LIKE wildcards in it match themselves). Empty = any source.
	SourcePrefix string
	Limit        int
	Offset       int
}

// Pipeline represents an ingestion pipeline configuration.
type Pipeline struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Steps       []StepRef      `json:"steps"`
	IsBuiltIn   bool           `json:"is_built_in"`
	Archived    bool           `json:"archived"`
	Sandbox     *SandboxConfig `json:"sandbox,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// GetID satisfies kit/runtime/domain.Entity. Pipelines are looked up
// by Name across the storage layer (Get/Update/Delete/Archive all key
// on name); the UUID column is stored but never used as a lookup key.
// Returning Name keeps domain.Service.Delete(id) and Repository.Get(id)
// consistent with the rest of the pipeline manager.
func (p Pipeline) GetID() string { return p.Name }

// StepRef references a step with its configuration.
type StepRef struct {
	Name   string         `json:"name"`
	Config map[string]any `json:"config,omitempty"`
}

// SandboxConfig defines isolation settings for pipeline execution.
type SandboxConfig struct {
	Enabled        bool                     `json:"enabled"`
	ResourceLimits *ResourceLimitsConfig    `json:"resource_limits,omitempty"`
	Network        bool                     `json:"network"`
	Filesystem     *FilesystemSandboxConfig `json:"filesystem,omitempty"`
	IsolationLevel string                   `json:"isolation_level"` // "process" or "container"
}

// ResourceLimitsConfig defines resource constraints for sandboxed execution.
type ResourceLimitsConfig struct {
	MaxMemory string `json:"max_memory"` // e.g., "512MB"
	MaxCPU    string `json:"max_cpu"`    // e.g., "2.0"
	Timeout   string `json:"timeout"`    // e.g., "30s"
}

// FilesystemSandboxConfig defines filesystem access restrictions.
type FilesystemSandboxConfig struct {
	ReadOnly     bool `json:"read_only"`
	WriteAllowed bool `json:"write_allowed"`
}

// RegisteredStep represents an installed step available for pipelines.
type RegisteredStep struct {
	Name        string        `json:"name"`
	Source      string        `json:"source"` // "builtin", "local:<path>", "registry:<url>"
	Path        string        `json:"path"`
	Metadata    *StepMetadata `json:"metadata"`
	InstalledAt time.Time     `json:"installed_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
}

// StepMetadata contains information extracted from SKILL.md.
type StepMetadata struct {
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	License        string         `json:"license"`
	Version        string         `json:"version"`
	Author         string         `json:"author"`
	SupportedLangs []string       `json:"supported_languages,omitempty"`
	Execution      *StepExecution `json:"execution,omitempty"`
}

// Isolation levels an installed step runs under (ADR-058).
const (
	StepIsolationProcess   = "process"
	StepIsolationContainer = "container"
)

// StepExecution is how an installed step runs: SKILL.md's execution
// block, plus what install recorded about the files it accepted.
type StepExecution struct {
	// Type is "external": a program run per object over stdin/stdout.
	Type string `json:"type"`
	// Executable is the program, relative to the step's directory.
	Executable string `json:"executable"`
	// ConfigSchema is the JSON Schema the per-pipeline step config is
	// checked against when dpkms serve starts.
	ConfigSchema map[string]any `json:"config_schema,omitempty"`
	// MinimumIsolation is "process" (default) or "container".
	MinimumIsolation string `json:"minimum_isolation,omitempty"`
	// Network declares the step needs outbound network access. Only
	// container isolation enforces its absence.
	Network bool `json:"network,omitempty"`
	// ContainerImage is the image container isolation runs the
	// executable in; required for container isolation.
	ContainerImage string `json:"container_image,omitempty"`
	// Resources are the step's default limits.
	Resources StepResources `json:"resource_requirements,omitempty"`

	// ExecutableSHA256 is the hex SHA-256 of the executable install
	// accepted; every run refuses an executable that no longer matches.
	ExecutableSHA256 string `json:"executable_sha256"`
	// TrustLevel is the trust_level of the registry the step came from;
	// empty for a step installed from a local directory.
	TrustLevel string `json:"trust_level,omitempty"`
}

// StepResources are an installed step's resource limits.
type StepResources struct {
	MaxMemory string `json:"max_memory,omitempty"` // e.g. "256MB"
	MaxCPU    string `json:"max_cpu,omitempty"`    // e.g. "50%" or "0.5" (container only)
	Timeout   string `json:"timeout,omitempty"`    // e.g. "30s"
	MaxOutput string `json:"max_output,omitempty"` // stdout cap, e.g. "64MB"
}

// RegistryCapabilities declares optional features supported by a registry.
// Used in the capability handshake to warn clients before using unsupported features.
type RegistryCapabilities struct {
	EntitySync   bool `json:"entity_sync"`  // registry exposes /entities/index
	Taxonomy     bool `json:"taxonomy"`     // registry exposes /taxonomy
	Translations bool `json:"translations"` // registry includes i18n labels/descriptions
}

// RegistryManifest represents a registry's step manifest.
type RegistryManifest struct {
	Name             string               `json:"name"`
	Description      string               `json:"description"`
	Version          string               `json:"version"`
	MinClientVersion string               `json:"min_client_version,omitempty"`
	Capabilities     RegistryCapabilities `json:"capabilities,omitempty"`
	Steps            []ManifestStep       `json:"steps"`
	Supports         map[string]any       `json:"supports,omitempty"`
	// EntitlementURL is the endpoint to call before sync to check access.
	// When empty, no entitlement check is performed.
	EntitlementURL string `json:"entitlement_url,omitempty"`
	// Taxonomy is the embedded namespace list (used by the default bundled registry).
	Taxonomy []RegistryTaxonomyEntry `json:"taxonomy,omitempty"`
	// PublicKey is the hex-encoded Ed25519 public key used to verify registry
	// update signatures. When non-empty, the syncer will verify the
	// Content-Signature header (or .sig sidecar) on each sync response.
	PublicKey string `json:"public_key,omitempty"`
}

// RegistryTrustStatus summarises the signature-verification state of a cached registry.
type RegistryTrustStatus string

const (
	// RegistryTrustUnknown means no public key is declared — verification was skipped.
	RegistryTrustUnknown RegistryTrustStatus = "unknown"
	// RegistryTrustVerified means the last sync response passed Ed25519 verification.
	RegistryTrustVerified RegistryTrustStatus = "verified"
	// RegistryTrustFailed means the last sync response failed Ed25519 verification.
	RegistryTrustFailed RegistryTrustStatus = "failed"
)

// RegistryTaxonomyEntry is a localised namespace/tag node in a registry manifest.
type RegistryTaxonomyEntry struct {
	Namespace    string            `json:"namespace"`
	Title        string            `json:"title"`
	Description  string            `json:"description"`
	Labels       map[string]string `json:"labels,omitempty"`       // locale → label
	Descriptions map[string]string `json:"descriptions,omitempty"` // locale → description
}

// ManifestStep describes a step available in a registry.
//
// Archive is a gzipped tar of the step's directory (SKILL.md at its
// root), relative to the registry URL; SHA256 is the archive's hex
// SHA-256 digest, which install verifies before unpacking anything.
type ManifestStep struct {
	Name    string `json:"name"`
	Archive string `json:"archive"`
	SHA256  string `json:"sha256"`
	License string `json:"license"`
	Version string `json:"version"`
}

// RegistryCache stores fetched registry manifests with update tracking.
type RegistryCache struct {
	RegistryURL string            `json:"registry_url"`
	Manifest    *RegistryManifest `json:"manifest"`
	LastFetched time.Time         `json:"last_fetched"`
	ETag        string            `json:"etag"`
	AutoUpdate  bool              `json:"auto_update"`
	// TrustStatus records the outcome of the last signature verification attempt.
	TrustStatus RegistryTrustStatus `json:"trust_status,omitempty"`
	// KeyFingerprint is the SHA-256 fingerprint (hex) of the registry's declared public key.
	KeyFingerprint string `json:"key_fingerprint,omitempty"`
}

// EntitlementKind says which direction an entitlement row governs.
type EntitlementKind string

const (
	// EntitlementOutbound is this instance's entitlement on a remote
	// registry, fetched from the registry's /entitlements endpoint and
	// keyed by registry name.
	EntitlementOutbound EntitlementKind = "outbound"
	// EntitlementInbound is a grant an operator gives an authenticated
	// caller of this instance, keyed by principal ID.
	EntitlementInbound EntitlementKind = "inbound"
)

// Valid reports whether k is one of the defined kinds.
func (k EntitlementKind) Valid() bool {
	return k == EntitlementOutbound || k == EntitlementInbound
}

// RegistryEntitlement stores one entitlement row: a remote registry's
// /entitlements answer (Kind outbound, RegistryName = registry name) or
// an inbound grant (Kind inbound, RegistryName = principal ID).
// Namespaces contains glob patterns (e.g. "ai.*"). Rows are keyed by
// (Kind, RegistryName): the two kinds never overwrite each other.
type RegistryEntitlement struct {
	Kind         EntitlementKind `json:"kind"`
	RegistryName string          `json:"registry_name"`
	Plan         string          `json:"plan"`
	Namespaces   []string        `json:"namespaces"`
	ExpiresAt    time.Time       `json:"expires_at,omitempty"`
	FetchedAt    time.Time       `json:"fetched_at"`
}

// SystemReminder represents a notification for the user.
type SystemReminder struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"` // "update", "alert", "info"
	Title     string    `json:"title"`
	Message   string    `json:"message"`
	Source    string    `json:"source"`
	ActionURL string    `json:"action_url,omitempty"`
	Dismissed bool      `json:"dismissed"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// PipelineFilter specifies criteria for listing pipelines.
type PipelineFilter struct {
	Name            string
	IncludeArchived bool
	OnlyArchived    bool
}

// Feed represents an RSS/Atom/JSON Feed subscription.
type Feed struct {
	ID           string     `json:"id"`
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	SiteURL      string     `json:"site_url"`
	Format       string     `json:"format"` // rss2.0, atom1.0, json1.1
	Status       string     `json:"status"` // active, paused, error, suspended, gone
	SyncInterval string     `json:"sync_interval"`
	ETag         string     `json:"etag"`
	LastModified string     `json:"last_modified"`
	LastSync     *time.Time `json:"last_sync,omitempty"`
	ErrorCount   int        `json:"error_count"`
	LastError    string     `json:"last_error"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// FeedItem tracks an ingested item from a feed.
type FeedItem struct {
	ID         string    `json:"id"`
	FeedID     string    `json:"feed_id"`
	GUID       string    `json:"guid"`
	Link       string    `json:"link"`
	ObjectID   string    `json:"object_id"`
	IngestedAt time.Time `json:"ingested_at"`
}

// FeedFilter specifies criteria for listing feeds.
type FeedFilter struct {
	Status string
	Limit  int
	Offset int
}

// Batch represents a batch import operation.
type Batch struct {
	ID           string       `json:"batch_id"`
	Format       string       `json:"format"`
	TotalRecords int          `json:"total"`
	Completed    int          `json:"completed"`
	Failed       int          `json:"failed"`
	Status       string       `json:"status"` // processing, completed, partial, dry_run_complete
	Errors       []BatchError `json:"errors,omitempty"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// BatchError records a per-line error in batch import.
type BatchError struct {
	Line  int    `json:"line"`
	Error string `json:"error"`
}

// BatchFilter specifies criteria for listing batches.
type BatchFilter struct {
	Status string
	Limit  int
	Offset int
}

// ImportRecord represents a single record in a batch import file.
type ImportRecord struct {
	Content  string         `json:"content"`
	Type     string         `json:"type,omitempty"`
	Tags     []string       `json:"tags,omitempty"`
	Source   string         `json:"source,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// DetectorKind classifies how a Detector matches content.
type DetectorKind string

const (
	DetectorKindExtension  DetectorKind = "extension"
	DetectorKindURLPattern DetectorKind = "url_pattern"
)

// DetectorRecord is a persisted detector configuration.
type DetectorRecord struct {
	ID           string       `json:"id"`
	Kind         DetectorKind `json:"kind"`
	Name         string       `json:"name"`          // human label
	PipelineName string       `json:"pipeline_name"` // which pipeline it routes to
	Pattern      string       `json:"pattern"`       // extension (.pdf) or URL regex
	Priority     int          `json:"priority"`      // lower = higher priority (default 100)
	Enabled      bool         `json:"enabled"`
	CreatedAt    time.Time    `json:"created_at"`
	UpdatedAt    time.Time    `json:"updated_at"`
}

// DetectorFilter for listing.
type DetectorFilter struct {
	Kind    DetectorKind
	Enabled *bool // nil = all, true = enabled only, false = disabled only
	Limit   int
	Offset  int
}

// ProximityFactors holds per-dimension proximity scores or weights.
type ProximityFactors struct {
	Semantic   float64 `json:"semantic"`
	Temporal   float64 `json:"temporal"`
	Entity     float64 `json:"entity"`
	Origin     float64 `json:"origin"`
	Behavioral float64 `json:"behavioral"`
}

// ProximityScore represents the computed proximity between two knowledge objects.
// ObjectA < ObjectB is enforced to ensure canonical ordering.
type ProximityScore struct {
	ObjectA    string           `json:"object_a"`
	ObjectB    string           `json:"object_b"`
	Score      float64          `json:"score"`
	Factors    ProximityFactors `json:"factors"`
	Weights    ProximityFactors `json:"weights"`
	ComputedAt time.Time        `json:"computed_at"`
}

// ProximityStats summarises aggregate statistics about the proximity index.
type ProximityStats struct {
	TotalPairs      int64   `json:"total_pairs"`
	AvgScore        float64 `json:"avg_score"`
	MaxScore        float64 `json:"max_score"`
	HighProximity   int64   `json:"high_proximity"`   // score >= 0.7
	MediumProximity int64   `json:"medium_proximity"` // score 0.4–0.7
	LowProximity    int64   `json:"low_proximity"`    // score 0.2–0.4
}

// WatchConfig is the persisted configuration for a directory watch.
type WatchConfig struct {
	ID               string    `json:"id"`
	Path             string    `json:"path"`
	Mode             string    `json:"mode"` // "generic" | "obsidian" | "logseq"
	IncludePatterns  []string  `json:"include_patterns"`
	ExcludePatterns  []string  `json:"exclude_patterns"`
	DebounceMS       int       `json:"debounce_ms"`
	Status           string    `json:"status"` // "active" | "paused"
	PipelineOverride string    `json:"pipeline_override"`
	ExpiryTTL        string    `json:"expiry_ttl,omitempty"`
	ExpiryScope      string    `json:"expiry_scope,omitempty"`
	Encrypt          bool      `json:"encrypt,omitempty"`
	EncryptScope     string    `json:"encrypt_scope,omitempty"`
	LastError        string    `json:"last_error"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// WatchFileRecord tracks the last-known state of a file under a watch.
type WatchFileRecord struct {
	WatchID     string    `json:"watch_id"`
	FilePath    string    `json:"file_path"`
	ObjectID    string    `json:"object_id"`
	ContentHash string    `json:"content_hash"`
	LastSeen    time.Time `json:"last_seen"`
}

// MeteringEventType enumerates the events tracked for paid registry access.
type MeteringEventType string

const (
	MeteringEventEntityResolve MeteringEventType = "entity_resolve"
	MeteringEventContentPull   MeteringEventType = "content_pull"
	MeteringEventTaxonomySync  MeteringEventType = "taxonomy_sync"
)

// MeteringEvent records one billable access for a registry.
type MeteringEvent struct {
	ID           string            `json:"id"`
	RegistryName string            `json:"registry_name"`
	EventType    MeteringEventType `json:"event_type"`
	Namespace    string            `json:"namespace,omitempty"`
	Count        int               `json:"count"`
	OccurredAt   time.Time         `json:"occurred_at"`
}

// MeteringFilter restricts metering queries.
type MeteringFilter struct {
	RegistryName string
	EventType    MeteringEventType
	After        time.Time
	Before       time.Time
}

// MeteringAggregate is the aggregated count per registry+event_type for a period.
type MeteringAggregate struct {
	RegistryName string            `json:"registry_name"`
	EventType    MeteringEventType `json:"event_type"`
	Total        int               `json:"total"`
}

// QuotaConfig declares soft (warn) and hard (limit) quota thresholds.
// Limit == 0 means unlimited.
type QuotaConfig struct {
	// Limit is the hard cap; 0 = unlimited.
	Limit int `json:"limit" yaml:"limit"`
	// WarnAt is the count at which a warning is emitted (0 = default 80% of Limit).
	WarnAt int `json:"warn_at" yaml:"warn_at"`
	// ResetsAt is an informational reset timestamp (e.g. billing period end).
	ResetsAt time.Time `json:"resets_at" yaml:"resets_at"`
}

// JobPrincipalUnresolved is the Job.UserPrincipal of a job a restricted
// caller with no resolved principal submitted: it names no principal (a
// principal id never holds a U), so the job's viewer sees nothing.
const JobPrincipalUnresolved = "unresolved"

// OwnerPrincipal is the principal id of the instance owner (ADR-079).
// Per-principal rows (search history, saved searches, the resurfacing
// queue) written without a principal belong to it: stores substitute it
// for an empty OwnerPrincipal, and the columns default to it.
const OwnerPrincipal = "owner"

// PrincipalOrOwner returns p, or OwnerPrincipal when p is empty: the
// value a store writes to an owner_principal column.
func PrincipalOrOwner(p string) string {
	if p == "" {
		return OwnerPrincipal
	}
	return p
}

// SavedSearch is a persisted named search query with optional alert config (US-0054).
type SavedSearch struct {
	ID        string `json:"id"`
	Name      string `json:"name"`       // unique human-readable identifier
	Query     string `json:"query"`      // RSQL or NLQ query text
	ProfileID string `json:"profile_id"` // optional focus profile
	AlertOn   string `json:"alert_on"`   // "" | "new-results"
	Notify    string `json:"notify"`     // notification channel: "" | "email" | ...
	// OwnerPrincipal is the principal the search belongs to; empty on
	// write means OwnerPrincipal (the instance owner).
	OwnerPrincipal string    `json:"owner_principal"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// SavedSearchFilter restricts saved search listing.
type SavedSearchFilter struct {
	ProfileID string
	// OwnerPrincipal, when set, keeps that principal's searches only.
	OwnerPrincipal string
	Limit          int
	Offset         int
}

// SearchHistoryEntry is one record in the search history log (US-0055).
type SearchHistoryEntry struct {
	ID             string `json:"id"`
	Query          string `json:"query"`
	ProfileID      string `json:"profile_id"`
	StrategiesUsed string `json:"strategies_used"` // comma-separated strategy names
	ResultCount    int    `json:"result_count"`
	// OwnerPrincipal is the principal that ran the search; empty on
	// write means OwnerPrincipal (the instance owner).
	OwnerPrincipal string    `json:"owner_principal"`
	SearchedAt     time.Time `json:"searched_at"`
}

// SearchHistoryFilter restricts search history queries.
type SearchHistoryFilter struct {
	ProfileID string
	// OwnerPrincipal, when set, keeps that principal's entries only.
	// Clear requires it.
	OwnerPrincipal string
	Limit          int
	Offset         int
}

// TagQuery selects the tag labels TagCounts counts.
type TagQuery struct {
	// Prefix keeps labels starting with it, ignoring case; empty keeps all.
	Prefix string
	// Limit caps the rows; zero or less is no cap.
	Limit int
}

// TagCount is a tag label and the number of active objects carrying it.
type TagCount struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}
