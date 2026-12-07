package steps

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Defaults of the claim extractor (ADR-087 section 3).
const (
	// DefaultClaimWindowChars is the size of the stretch of text read in
	// one model call.
	DefaultClaimWindowChars = 3000
	// DefaultClaimMaxWindows and DefaultClaimMaxClaims cap what one object
	// costs: the windows read and the claims kept.
	DefaultClaimMaxWindows = 8
	DefaultClaimMaxClaims  = 40

	// claimsPerWindow is how many claims one window is asked for.
	claimsPerWindow = 6
	// claimCallTokens caps the reply of one call where the provider
	// can cap it.
	claimCallTokens = 1536
	// claimCallTimeout bounds one call: a model that does not stop
	// writing is cut off and its window is lost, not the object.
	claimCallTimeout = 4 * time.Minute
	// claimFailureLimit is how many windows in a row may fail before the
	// step gives the object up.
	claimFailureLimit = 2

	minQuoteRunes = 12
	maxQuoteRunes = 800
	maxPropRunes  = 300
	maxAsOfRunes  = 10
)

// ClaimExtractor reads the whole of an object's text, window by window, up
// to its caps, and adds one claim node per statement the model quotes
// verbatim: the proposition in the passage's language, the quote, the
// offsets of the quote in the text (found by code, never taken from the
// model), the language, the kind and the date the statement holds. A
// statement whose quote is not in the window, character for character
// bar the white space, is a paraphrase and is dropped. With no model the
// step does nothing.
type ClaimExtractor struct {
	pipeline.BaseContract
	llm        providers.LLMProvider
	windowSize int
	maxWindows int
	maxClaims  int
	observer   func(ClaimWindowReport)
}

// ClaimWindowReport is what one window yielded, for tests and measures.
type ClaimWindowReport struct {
	Window int
	// Proposed is the claims the model returned; Verbatim of them quoted
	// the window character for character, Recovered only with white space
	// read loosely; the rest were paraphrases or unusable and are dropped.
	Proposed, Verbatim, Recovered int
	// Kept is the claims that became nodes. LangFixed of them came back
	// with a proposition in another language than their passage and carry
	// the quote as proposition instead.
	Kept, LangFixed int
	// Duration is the model call.
	Duration time.Duration
	// Err is why the window gave nothing, nil otherwise.
	Err error
}

// ClaimOption configures a ClaimExtractor.
type ClaimOption func(*ClaimExtractor)

// WithClaimCaps sets the windows and claims one object may cost; a value
// not above zero keeps the default.
func WithClaimCaps(maxWindows, maxClaims int) ClaimOption {
	return func(c *ClaimExtractor) {
		if maxWindows > 0 {
			c.maxWindows = maxWindows
		}
		if maxClaims > 0 {
			c.maxClaims = maxClaims
		}
	}
}

// WithClaimWindow sets the characters read per call; a value not above
// zero keeps the default.
func WithClaimWindow(chars int) ClaimOption {
	return func(c *ClaimExtractor) {
		if chars > 0 {
			c.windowSize = chars
		}
	}
}

// WithClaimObserver reports every window the step reads.
func WithClaimObserver(f func(ClaimWindowReport)) ClaimOption {
	return func(c *ClaimExtractor) { c.observer = f }
}

// NewClaimExtractor creates a ClaimExtractor without a model (no-op).
func NewClaimExtractor() *ClaimExtractor {
	return &ClaimExtractor{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Requires:  []string{"RawContent"},
			Produces:  []string{"Graph", "Metadata"},
			Resources: []string{pipeline.ResourceLLM},
			Version:   1,
		}),
		windowSize: DefaultClaimWindowChars,
		maxWindows: DefaultClaimMaxWindows,
		maxClaims:  DefaultClaimMaxClaims,
	}
}

// NewClaimExtractorWithLLM creates a ClaimExtractor that reads through llm.
func NewClaimExtractorWithLLM(llm providers.LLMProvider, opts ...ClaimOption) *ClaimExtractor {
	c := NewClaimExtractor()
	c.llm = llm
	for _, o := range opts {
		o(c)
	}
	return c
}

func (c *ClaimExtractor) Name() string { return "claim_extractor" }

func (c *ClaimExtractor) ProviderUses(context.Context) []pipeline.ProviderUse { return llmUses(c.llm) }

// claimItem is one claim as the model wrote it.
type claimItem struct {
	Proposition string   `json:"proposition"`
	Quote       string   `json:"quote"`
	Kind        string   `json:"kind"`
	Entities    []string `json:"entities"`
	AsOf        string   `json:"as_of"`
	Confidence  *float64 `json:"confidence"`
}

// claimRun is the state of one extraction over one object.
type claimRun struct {
	c        *ClaimExtractor
	draft    *storage.KnowledgeObject
	docLang  string
	mentions []mentionName
	seen     map[string]bool // stable keys already held
	nodes    []storage.GraphNode
	edges    []storage.GraphEdge
	next     int // next ordinal wanted
	capped   string
	// winLang is the language of the window being read ("" when unknown).
	winLang string
	// langFixed counts the propositions replaced in the window being read.
	langFixed int
}

func (c *ClaimExtractor) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if !canGenerate(c.llm) || draft.ID == "" || hasNoTranscript(draft) || len(strings.TrimSpace(draft.RawContent)) < 50 {
		return draft, nil
	}
	run := &claimRun{
		c: c, draft: draft, seen: map[string]bool{},
		docLang:  documentLanguage(draft, draft.RawContent),
		mentions: mentionNames(draft),
	}
	if draft.Graph != nil {
		for _, n := range draft.Graph.Nodes {
			if cl, ok := draft.Graph.ClaimOf(n); ok && cl.StableKey != "" {
				run.seen[cl.StableKey] = true
			}
		}
	}
	// A cap an earlier run recorded must not outlive the text it cut.
	delete(draft.Metadata, storage.MetaClaimsTruncated)
	delete(draft.Metadata, storage.MetaClaimsCappedBy)

	if err := run.read(ctx); err != nil {
		return draft, err
	}
	run.attach()
	if run.capped != "" {
		if draft.Metadata == nil {
			draft.Metadata = map[string]any{}
		}
		draft.Metadata[storage.MetaClaimsTruncated] = true
		draft.Metadata[storage.MetaClaimsCappedBy] = run.capped
	}
	return draft, nil
}

// read walks the windows in order until the caps or the text end. It
// returns an error only for a cancelled context: a window the model could
// not answer is lost, not the object.
func (r *claimRun) read(ctx context.Context) error {
	c := r.c
	windows := claimWindows(r.draft.RawContent, c.windowSize)
	if len(windows) > c.maxWindows {
		r.capped = storage.ClaimCapWindows
		windows = windows[:c.maxWindows]
	}
	failures := 0
	for i, w := range windows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(r.nodes) >= c.maxClaims {
			// Text is left unread because the claim slots are full.
			r.capped = storage.ClaimCapClaims
			break
		}
		rep, err := r.window(ctx, i, w)
		if c.observer != nil {
			c.observer(rep)
		}
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			failures++
			if failures >= claimFailureLimit {
				break
			}
			continue
		}
		failures = 0
	}
	return nil
}

// window asks the model for the claims of one window and keeps those whose
// quote the window holds.
func (r *claimRun) window(ctx context.Context, index int, w claimWindow) (ClaimWindowReport, error) {
	rep := ClaimWindowReport{Window: index}
	text := r.draft.RawContent[w.start:w.end]
	r.winLang, r.langFixed = "", 0
	if d := doclang.Detect(text); d.Known() {
		r.winLang = d.Code
	}
	start := time.Now()
	callCtx, cancel := context.WithTimeout(ctx, claimCallTimeout)
	defer cancel()
	reply, err := providers.GenerateReply(callCtx, providers.WithMaxTokens(r.c.llm, claimCallTokens), claimPrompt(text))
	rep.Duration = time.Since(start)
	if err != nil {
		rep.Err = err
		return rep, err
	}
	items, ok := readClaimReply(reply.Text)
	if !ok {
		providers.ReportUnusableReply(ctx, "claim_extractor", "not a JSON array of claims")
		rep.Err = errors.New("unusable reply")
		return rep, rep.Err
	}
	rep.Proposed = len(items)
	for _, it := range items {
		node, edges, exact, ok := r.build(text, w.start, it)
		if !ok {
			continue
		}
		if exact {
			rep.Verbatim++
		} else {
			rep.Recovered++
		}
		if len(r.nodes) >= r.c.maxClaims {
			r.capped = storage.ClaimCapClaims
			break
		}
		r.nodes = append(r.nodes, node)
		r.edges = append(r.edges, edges...)
		key, _ := node.Metadata[storage.ClaimMetaStableKey].(string)
		r.seen[key] = true
		rep.Kept++
	}
	rep.LangFixed = r.langFixed
	return rep, nil
}

// build turns one claim of the model into a node, or reports that it is
// not one: no proposition, a quote not in the window (a paraphrase), a quote
// too short to anchor anything or one already held.
func (r *claimRun) build(window string, winStart int, it claimItem) (storage.GraphNode, []storage.GraphEdge, bool, bool) {
	var zero storage.GraphNode
	prop := cleanOneLine(it.Proposition, maxPropRunes)
	quote := strings.TrimSpace(trimQuoteMarks(it.Quote))
	if n := utf8.RuneCountInString(quote); prop == "" || n < minQuoteRunes || n > maxQuoteRunes {
		return zero, nil, false, false
	}
	s, e, exact, ok := locateQuote(window, quote)
	if !ok {
		return zero, nil, false, false
	}
	raw := r.draft.RawContent
	bs, be := winStart+s, winStart+e
	source := raw[bs:be]
	key := claimStableKey(source)
	if r.seen[key] {
		return zero, nil, false, false
	}
	prop = r.inPassageLanguage(prop, source)
	rs := utf8.RuneCountInString(raw[:bs])
	re := rs + utf8.RuneCountInString(source)
	// The stored offsets and the stored quote must agree: the invariant
	// every consumer relies on, checked here against the text itself.
	if got, ok := storage.QuoteAt(raw, rs, re); !ok || got != source {
		return zero, nil, false, false
	}

	id := storage.NewNodeID(r.draft.ID, storage.NodeTypeClaim, r.ordinal())
	md := map[string]any{
		storage.ClaimMetaQuoteStart: rs,
		storage.ClaimMetaQuoteEnd:   re,
		storage.ClaimMetaLang:       r.language(source, window),
		storage.ClaimMetaKind:       claimKind(it.Kind),
		storage.ClaimMetaStableKey:  key,
	}
	if asOf, basis := r.asOf(it.AsOf, window); asOf != "" {
		md[storage.ClaimMetaAsOf] = asOf
		md[storage.ClaimMetaAsOfBasis] = basis
	}
	if it.Confidence != nil && *it.Confidence >= 0 && *it.Confidence <= 1 {
		md[storage.ClaimMetaConfidence] = *it.Confidence
	}
	node := storage.GraphNode{
		ID: id, NodeType: storage.NodeTypeClaim, Label: prop, Content: source,
		Order: len(r.nodes), Metadata: md,
	}
	return node, r.entityEdges(id, it.Entities, source+" "+prop), exact, true
}

// inPassageLanguage is prop when it is in the language of its window, or
// when either language cannot be told; a proposition the model translated
// into another language is replaced by the quote, which is in the passage's
// language by construction.
func (r *claimRun) inPassageLanguage(prop, quote string) string {
	if r.winLang == "" {
		return prop
	}
	d := doclang.Detect(prop)
	if !d.Known() || d.Code == r.winLang {
		return prop
	}
	r.langFixed++
	return cleanOneLine(quote, maxPropRunes)
}

// ordinal is the ordinal of the next claim node: the lowest free one at or
// above the step's own running index.
func (r *claimRun) ordinal() int {
	g := r.draft.Graph
	if g == nil {
		g = &storage.ObjectGraph{}
	}
	o := storage.FreeOrdinal(g, r.draft.ID, storage.NodeTypeClaim, r.next)
	r.next = o + 1
	return o
}

// language is the language of the passage: that of the quote when it is
// long enough to tell, else of its window, else of the document.
func (r *claimRun) language(quote, window string) string {
	for _, text := range []string{quote, window} {
		if d := doclang.Detect(text); d.Known() {
			return d.Code
		}
	}
	if r.docLang != "" {
		return r.docLang
	}
	return storage.LabelLangUndetermined
}

var asOfRe = regexp.MustCompile(`^\d{4}(-\d{2}(-\d{2})?)?$`)

// asOf is the date the claim holds and where it came from: the date the
// model read in the window when that year is written there, else the
// object's own date, else the time it was captured.
func (r *claimRun) asOf(modelDate, window string) (string, string) {
	d := strings.TrimSpace(modelDate)
	if len(d) <= maxAsOfRunes && asOfRe.MatchString(d) && strings.Contains(window, d[:4]) {
		return d, storage.ClaimBasisExplicit
	}
	for _, k := range []string{"published_at", "published", "date", "created"} {
		if s, _ := r.draft.Metadata[k].(string); s != "" {
			if t, ok := parseDate(s); ok {
				return t.Format("2006-01-02"), storage.ClaimBasisObject
			}
		}
	}
	if !r.draft.CreatedAt.IsZero() {
		return r.draft.CreatedAt.UTC().Format("2006-01-02"), storage.ClaimBasisCapture
	}
	return "", ""
}

// parseDate reads the date layouts metadata carries.
func parseDate(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02", time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// mentionName is an entity the object mentions: the URI of its mention
// and the surface forms that name it.
type mentionName struct {
	uri   string
	norms []string
}

// mentionNames lists the entities of draft's entity_mention nodes with the
// name each was written under, folded.
func mentionNames(draft *storage.KnowledgeObject) []mentionName {
	if draft.Graph == nil {
		return nil
	}
	var out []mentionName
	for _, n := range draft.Graph.Nodes {
		if n.NodeType != storage.NodeTypeEntityMention || n.Label == "" {
			continue
		}
		m := mentionName{uri: n.Label}
		if s, _ := n.Metadata[MetaEntityLabel].(string); s != "" {
			m.norms = append(m.norms, entitylabel.Norm(s))
		}
		for _, alt := range storage.MentionNodeAltLabels(n.Metadata) {
			if norm := entitylabel.Norm(alt.Label); norm != "" && !slices.Contains(m.norms, norm) {
				m.norms = append(m.norms, norm)
			}
		}
		if slug := storage.MentionTargetSlug(n.Label); slug != "" {
			if _, name, ok := strings.Cut(slug, "/"); ok {
				m.norms = append(m.norms, entitylabel.Norm(strings.ReplaceAll(name, "-", " ")))
			}
		}
		out = append(out, m)
	}
	return out
}

// entityEdges returns the references edges from claim node id to the
// entities it is about: those the model named that match a mention of the
// object, and those whose name the quote or proposition holds literally.
// An entity the object does not mention is never created here.
func (r *claimRun) entityEdges(id string, named []string, text string) []storage.GraphEdge {
	wanted := map[string]bool{}
	for _, n := range named {
		norm := entitylabel.Norm(n)
		if norm == "" {
			continue
		}
		for _, m := range r.mentions {
			if slices.Contains(m.norms, norm) {
				wanted[m.uri] = true
			}
		}
	}
	padded := " " + entitylabel.Norm(text) + " "
	for _, m := range r.mentions {
		for _, n := range m.norms {
			if utf8.RuneCountInString(n) >= 3 && strings.Contains(padded, " "+n+" ") {
				wanted[m.uri] = true
			}
		}
	}
	var edges []storage.GraphEdge
	for _, m := range r.mentions { // mention order keeps the output stable
		if wanted[m.uri] {
			edges = append(edges, storage.GraphEdge{
				ID: fmt.Sprintf("%s->%s", id, m.uri), FromID: id, ToID: m.uri,
				EdgeType: storage.EdgeTypeReferences,
			})
		}
	}
	return edges
}

// attach writes the claims into the draft's graph: each node, the contains
// edge from the object and its references edges.
func (r *claimRun) attach() {
	if len(r.nodes) == 0 {
		return
	}
	d := r.draft
	if d.Graph == nil {
		d.Graph = &storage.ObjectGraph{}
	}
	order := 0
	for _, n := range d.Graph.Nodes {
		if n.ProducedBy() != "" {
			order++
		}
	}
	for _, n := range r.nodes {
		n.Order = order
		order++
		d.Graph.Nodes = append(d.Graph.Nodes, n)
		d.Graph.Edges = append(d.Graph.Edges, storage.GraphEdge{
			ID: fmt.Sprintf("%s->%s", d.ID, n.ID), FromID: d.ID, ToID: n.ID,
			EdgeType: storage.EdgeTypeContains,
		})
	}
	d.Graph.Edges = append(d.Graph.Edges, r.edges...)
}

// claimStableKey is the hash of the normalised quote: the same statement
// has the same key whatever its offsets, so links survive a re-derivation.
func claimStableKey(quote string) string {
	sum := sha256.Sum256([]byte(entitylabel.Norm(quote)))
	return hex.EncodeToString(sum[:8])
}

// claimKind reads the kind the model gave; anything unknown is a fact.
func claimKind(s string) string {
	k := strings.ToLower(strings.TrimSpace(s))
	k = strings.ReplaceAll(strings.ReplaceAll(k, "-", "_"), " ", "_")
	if slices.Contains(storage.ClaimKinds, k) {
		return k
	}
	return storage.ClaimKindFact
}

// cleanOneLine trims s to one line of at most max characters.
func cleanOneLine(s string, max int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != ' ' {
			return ' '
		}
		return r
	}, s)), " ")
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// trimQuoteMarks strips the quotation marks and the ellipses a model puts
// around a quote it copied.
func trimQuoteMarks(s string) string {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, "\"'`“”«»‘’")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "..."), "…")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "..."), "…")
	return s
}

// readClaimReply reads the model's claims after any reasoning block: a
// JSON array of items, or an object holding one under "claims". A reply cut
// off mid-array yields the items it finished. ok is false when the reply
// holds no array at all; a blank reply and "[]" are no claims.
func readClaimReply(reply string) ([]claimItem, bool) {
	body := strings.TrimSpace(stripThinkBefore(reply, "["))
	if body == "" || isNoAnswer(body) {
		return nil, true
	}
	start := strings.Index(body, "[")
	if start < 0 {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(body[start:]))
	if _, err := dec.Token(); err != nil { // the opening bracket
		return nil, false
	}
	var items []claimItem
	for dec.More() {
		var it claimItem
		if err := dec.Decode(&it); err != nil {
			break // cut off or malformed: keep what is whole
		}
		items = append(items, it)
	}
	return items, true
}

// claimPrompt is the instruction for one window. The text follows the
// instruction unchanged: the quote the model copies must be found in it.
func claimPrompt(window string) string {
	lang := doclang.Instruction(doclang.Detect(window), "proposition of every claim")
	if lang != "" {
		lang = "\n" + lang + " Do not translate it.\n"
	}
	return fmt.Sprintf(`Extract the factual claims of the passage below. A claim is one atomic, self-contained statement.
%s
Return only a JSON array, no explanation, at most %d items. Each item is an object:
{"proposition": the statement in your own words, in the SAME LANGUAGE as the passage (never translate),
 "quote": the exact sentence or clause of the passage that states it, copied character for character,
 "kind": one of fact, event, decision, open_question, commitment,
 "entities": the names of the people, organizations, places or things it is about, as written in the passage,
 "as_of": the date the statement holds if the passage writes one (YYYY, YYYY-MM or YYYY-MM-DD), else ""}

Rules: the quote must be copied exactly from the passage: no translation, no rewording, no ellipsis, no quotation marks added; keep it under 300 characters. Skip headings, navigation, greetings and anything that states nothing. Return [] when the passage has no claim.

Passage:
%s`, lang, claimsPerWindow, window)
}
