package consolidate

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/search/ftsq"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const entityURIPrefix = "ctxt://entity/"

// setEntity is an entity the set expands.
type setEntity struct {
	slug    string
	members []string
	// linked is true for an entity the query names by a whole label; named
	// also covers an entity of the seed whose label shares the query's
	// distinctive words ("Louvre" for "Musée du Louvre").
	linked  bool
	named   bool
	weight  float64
	objects int
	hub     bool
	labels  []storage.EntityLabel
}

// cand is one claim the set may state.
type cand struct {
	claim    storage.Claim
	obj      *storage.KnowledgeObject
	objScore float64
	entityW  float64
}

// collector gathers the entity set and the candidate claims.
type collector struct {
	ctx context.Context
	// qterms are the folded content words of the query alone.
	qterms  termSet
	d       Deps
	in      Input
	lim     Limits
	total   int
	seed    map[string]SeedObject
	maxSeed float64

	// aboutLinked holds the objects read for a query-linked entity.
	aboutLinked map[string]bool

	ents   []*setEntity
	cands  map[string]*cand
	order  []string
	objs   map[string]*storage.KnowledgeObject
	hidden map[string]bool

	truncated []string
	// sawJudged is true when a verdict marker of the claim linker touched
	// a candidate: the linker ran over it, whatever it found.
	sawJudged  bool
	hubSkipped []string
}

func (c *collector) addTrunc(reason string) {
	for _, r := range c.truncated {
		if r == reason {
			return
		}
	}
	c.truncated = append(c.truncated, reason)
}

// allowed reports whether objID is inside the consolidation scope.
// A nil AllowedObjects map means the consolidation is unscoped.
func (c *collector) allowed(objID string) bool {
	if c.in.AllowedObjects == nil {
		return true
	}
	return c.in.AllowedObjects[objID]
}

// isNoTranscript reports whether o is explicitly marked as lacking a
// transcript (e.g. a caption-less YouTube episode).
func isNoTranscript(o *storage.KnowledgeObject) bool {
	if o == nil || o.Metadata == nil {
		return false
	}
	if v, ok := o.Metadata["no_transcript"].(bool); ok && v {
		return true
	}
	status, _ := o.Metadata["transcript_status"].(string)
	return status == "no_transcript"
}

// getObject reads an object through the viewer's store; a hidden, missing,
// or out-of-scope one is nil.
func (c *collector) getObject(id string) (*storage.KnowledgeObject, error) {
	if !c.allowed(id) {
		return nil, nil
	}
	if o, ok := c.objs[id]; ok {
		return o, nil
	}
	if c.hidden[id] {
		return nil, nil
	}
	o, err := c.d.Objects.Get(c.ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		c.hidden[id] = true
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("consolidate: read object %s: %w", id, err)
	}
	c.keep(o)
	if c.hidden[id] {
		return nil, nil
	}
	return o, nil
}

// keep remembers a read object unless the viewer may not have its claims or
// it falls outside the consolidation scope.
func (c *collector) keep(o *storage.KnowledgeObject) {
	if o == nil || !c.allowed(o.ID) {
		return
	}
	if o.Type == EntityPageType || (c.d.Restricted && len(o.Classes) > 0) || (isNoTranscript(o) && strings.TrimSpace(o.RawContent) == "") {
		c.hidden[o.ID] = true
		return
	}
	c.objs[o.ID] = o
}

// canonical is the entity slug stands for: the row it is merged into, or
// itself when it is not merged or the viewer does not see the row.
func (c *collector) canonical(slug string) string {
	e, err := c.d.Entities.Get(c.ctx, slug)
	if err != nil || e == nil || e.MergedInto == "" {
		return slug
	}
	return e.MergedInto
}

// mentionCount is how many objects mention the entity and all it absorbed.
func (c *collector) mentionCount(members []string) (int, error) {
	n := 0
	for _, m := range members {
		k, err := c.d.Edges.CountMentionsTo(c.ctx, storage.EdgeEndpointEntity, entityURIPrefix+m)
		if err != nil {
			return 0, fmt.Errorf("consolidate: count mentions of %s: %w", m, err)
		}
		n += k
	}
	return n, nil
}

func (c *collector) isHub(objects int) bool {
	return objects >= hubFloor && c.total > 0 && float64(objects) > c.lim.HubFraction*float64(c.total)
}

// buildEntities picks the entities to expand: the query's, then those the
// seed objects mention by seed frequency and rarity. Hubs are noted and
// never expanded.
func (c *collector) buildEntities() error {
	if err := c.countCorpus(); err != nil {
		return err
	}
	have := map[string]bool{}
	add := func(e *setEntity) error {
		n, err := c.mentionCount(e.members)
		if err != nil {
			return err
		}
		e.objects = n
		e.hub = c.isHub(n)
		if e.hub {
			c.hubSkipped = append(c.hubSkipped, e.slug)
		}
		c.ents = append(c.ents, e)
		return nil
	}
	for _, q := range c.in.Linked {
		if have[q.Slug] {
			continue
		}
		have[q.Slug] = true
		if err := add(&setEntity{slug: q.Slug, members: q.Members, linked: true, weight: 1, labels: q.Labels}); err != nil {
			return err
		}
	}
	scores, members, err := c.seedMentions()
	if err != nil {
		return err
	}
	type ranked struct {
		slug  string
		score float64
	}
	var rs []ranked
	for slug, s := range scores {
		if have[slug] {
			continue
		}
		rs = append(rs, ranked{slug, s})
	}
	sort.Slice(rs, func(i, j int) bool {
		if rs[i].score != rs[j].score {
			return rs[i].score > rs[j].score
		}
		return rs[i].slug < rs[j].slug
	})
	for i, r := range rs {
		if len(c.ents) >= c.lim.Entities+len(c.hubSkipped) {
			break
		}
		e := &setEntity{slug: r.slug, members: members[r.slug], weight: 0.6}
		if i < maxNamedCandidates && c.d.Entities != nil {
			if labels, err := c.d.Entities.Labels(c.ctx, r.slug); err == nil && c.namedBy(labels) {
				e.labels = labels
				if c.seedSaysAbout(e) {
					e.named, e.weight = true, 0.9
				}
			}
		}
		if err := add(e); err != nil {
			return err
		}
	}
	c.ents = c.capEntities()
	return nil
}

// countCorpus sets the corpus size the hub share is taken of.
func (c *collector) countCorpus() error {
	if c.total = c.d.Corpus; c.total != 0 {
		return nil
	}
	_, total, err := c.d.Objects.List(c.ctx, storage.ObjectFilter{Limit: 1})
	if err != nil {
		return fmt.Errorf("consolidate: count objects: %w", err)
	}
	_, pages, err := c.d.Objects.List(c.ctx, storage.ObjectFilter{Type: EntityPageType, Limit: 1})
	if err != nil {
		return fmt.Errorf("consolidate: count entity pages: %w", err)
	}
	c.total = total - pages
	return nil
}

// capEntities keeps the expandable entities, capped, the ones the query
// names first; hubs stay listed after them.
func (c *collector) capEntities() []*setEntity {
	var keep, hubs []*setEntity
	for _, e := range c.ents {
		if e.hub {
			hubs = append(hubs, e)
		}
	}
	for _, named := range []bool{true, false} {
		for _, e := range c.ents {
			if !e.hub && (e.linked || e.named) == named && len(keep) < c.lim.Entities {
				keep = append(keep, e)
			}
		}
	}
	return append(keep, hubs...)
}

// seedMentions scores the entities the seed objects mention: each
// mention adds the object's seed score times the entity's rarity, so a
// name every object carries counts for little. The members map holds the
// slugs each canonical entity answers to.
func (c *collector) seedMentions() (map[string]float64, map[string][]string, error) {
	scores := map[string]float64{}
	members := map[string][]string{}
	df := map[string]int{}
	for _, s := range c.in.Seed {
		if s.Object == nil || !c.allowed(s.Object.ID) {
			continue
		}
		edges, err := c.d.Edges.ListFrom(c.ctx, storage.EdgeEndpointObject, s.Object.ID)
		if err != nil {
			return nil, nil, fmt.Errorf("consolidate: mentions of %s: %w", s.Object.ID, err)
		}
		seenHere := map[string]bool{}
		for _, e := range edges {
			if e.EdgeType != storage.EdgeTypeMentions {
				continue
			}
			slug := storage.MentionTargetSlug(e.ToID)
			if slug == "" {
				continue
			}
			can := c.canonical(slug)
			if !containsStr(members[can], slug) {
				members[can] = append(members[can], slug)
			}
			if seenHere[can] {
				continue
			}
			seenHere[can] = true
			if _, ok := df[can]; !ok {
				n, err := c.mentionCount([]string{can})
				if err != nil {
					return nil, nil, err
				}
				df[can] = n
			}
			idf := math.Log(float64(c.total+1)/float64(df[can]+1)) + 1
			scores[can] += c.seedWeight(s) * idf
		}
	}
	for can, m := range members {
		if !containsStr(m, can) {
			members[can] = append([]string{can}, m...)
		}
	}
	return scores, members, nil
}

func (c *collector) seedWeight(s SeedObject) float64 {
	if c.maxSeed <= 0 {
		return 1
	}
	return s.Score / c.maxSeed
}

func containsStr(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// addClaims adds the claims of o that pass accept, up to the cap.
func (c *collector) addClaims(o *storage.KnowledgeObject, weight func(storage.Claim) float64) {
	if o == nil || !c.allowed(o.ID) {
		return
	}
	var score float64
	if s, ok := c.seed[o.ID]; ok {
		score = c.seedWeight(s)
	}
	for _, cl := range o.Claims() {
		w := weight(cl)
		if w <= 0 || c.cands[cl.ID] != nil {
			continue
		}
		if c.d.Restricted && claimClassed(o, cl.ID) {
			continue
		}
		if len(c.cands) >= c.lim.Candidates {
			c.addTrunc(TruncCandidates)
			return
		}
		c.cands[cl.ID] = &cand{claim: cl, obj: o, objScore: score, entityW: w}
		c.order = append(c.order, cl.ID)
	}
}

// claimClassed reports whether the claim node carries content classes.
func claimClassed(o *storage.KnowledgeObject, claimID string) bool {
	if o.Graph == nil {
		return false
	}
	for _, n := range o.Graph.Nodes {
		if n.ID == claimID {
			return len(storage.NodeClasses(n)) > 0
		}
	}
	return false
}

// expand reads the claims about the set's entities, in every language,
// and the claims of the seed objects the query's words hit.
func (c *collector) expand(terms termSet) error {
	for _, s := range c.in.Seed {
		c.keep(s.Object)
	}
	// The objects of each entity are read first, so that an object read
	// for an entity the query names is known when the seed is weighed.
	about := make([][]*storage.KnowledgeObject, len(c.ents))
	for i, e := range c.ents {
		if e.hub {
			continue
		}
		objs, err := c.objectsAbout(e.members)
		if err != nil {
			return err
		}
		for _, o := range objs {
			c.keep(o)
		}
		if e.linked || e.named {
			if err := c.markAbout(e, objs); err != nil {
				return err
			}
		}
		about[i] = objs
	}
	c.markStrongSeed()
	// Seed objects first: they are what the search ranked best.
	for _, s := range c.in.Seed {
		if s.Object == nil || !c.allowed(s.Object.ID) {
			continue
		}
		o := c.objs[s.Object.ID]
		c.addClaims(o, func(cl storage.Claim) float64 { return c.weigh(terms, cl, nil, o.ID) })
	}
	for i, e := range c.ents {
		for _, o := range about[i] {
			if ko := c.objs[o.ID]; ko != nil {
				c.addClaims(ko, func(cl storage.Claim) float64 { return c.weigh(terms, cl, e, o.ID) })
			}
		}
	}
	return nil
}

// minHits is how many of the query's words a claim must hold to enter a
// set on the words alone: two when the query names an entity (the set is
// about it, and a single shared word is how other topics drift in), one
// when it names none.
func (c *collector) minHits() int {
	for _, e := range c.ents {
		if (e.linked || e.named) && !e.hub {
			return 2
		}
	}
	return 1
}

// weigh is the weight a claim enters the set with, 0 to leave it out. A
// claim about a query-linked entity enters on that; a claim about another
// set entity, or about none, enters when it holds enough of the query's
// words. via is the entity whose objects were read, nil for the seed.
func (c *collector) weigh(terms termSet, cl storage.Claim, via *setEntity, objectID string) float64 {
	w := c.entityWeight(cl)
	hits := terms.hits(cl.Proposition + " " + cl.Quote)
	// An object read for an entity the query names is about it: what it
	// says is knowledge about the entity, and the ranking orders it.
	need := c.minHits()
	if c.aboutLinked[objectID] {
		need = 0
	}
	// A restricted viewer's render drops the references of a claim to
	// entities: the object was read for the entity, so a claim that holds
	// the query's words stands for it.
	if w == 0 && via != nil && c.d.Restricted && len(cl.Entities) == 0 && hits > 0 {
		w = 0.5 * via.weight
	}
	switch {
	case w >= 1:
		return w
	case w > 0 && hits >= need:
		return w
	case w == 0 && hits >= need:
		return 0.4
	}
	return 0
}

// entityWeight is the weight of the strongest set entity the claim is
// about, 0 when it is about none.
func (c *collector) entityWeight(cl storage.Claim) float64 {
	var w float64
	for _, e := range c.ents {
		if e.hub || e.weight <= w {
			continue
		}
		for _, m := range e.members {
			if containsStr(cl.Entities, m) {
				w = e.weight
				break
			}
		}
	}
	return w
}

// maxObjectsPerEntity bounds the objects read for one entity.
const maxObjectsPerEntity = 200

// objectsAbout lists the objects with a claim about any of members,
// through the viewer's store.
func (c *collector) objectsAbout(members []string) ([]*storage.KnowledgeObject, error) {
	if len(members) == 0 {
		return nil, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(members)), ",")
	args := make([]any, len(members))
	for i, m := range members {
		args[i] = m
	}
	objs, _, err := c.d.Objects.ListBySQL(c.ctx,
		"id IN (SELECT object_id FROM claim_index WHERE entity_slug IN ("+marks+"))",
		args, storage.ObjectFilter{Limit: maxObjectsPerEntity})
	if err != nil {
		return nil, fmt.Errorf("consolidate: claims about %s: %w", members[0], err)
	}
	if c.in.AllowedObjects == nil {
		return objs, nil
	}
	filtered := make([]*storage.KnowledgeObject, 0, len(objs))
	for _, o := range objs {
		if o != nil && c.allowed(o.ID) {
			filtered = append(filtered, o)
		}
	}
	return filtered, nil
}

// link is one claim link between two candidates.
type link struct {
	a, b string // for supersedes a is the newer
	typ  string // duplicates, complements, supersedes, contradicts
}

// conflicting reports whether the link states a conflict or a
// replacement, which the page bounds never split.
func (l link) conflicting() bool { return l.typ == LinkSupersedes || l.typ == LinkContradicts }

// followLinks reads the claim links of the candidates and one hop past
// them: a linked claim joins the set when its object is visible. A
// conflict partner joins even over the candidate cap, so a thread is
// never cut for want of a slot.
func (c *collector) followLinks() ([]link, error) {
	var links []link
	seen := map[string]bool{}
	first := append([]string(nil), c.order...)
	for _, id := range first {
		for _, dir := range []bool{true, false} {
			var edges []*storage.Edge
			var err error
			if dir {
				edges, err = c.d.Edges.ListFrom(c.ctx, EdgeEndpointClaim, id)
			} else {
				edges, err = c.d.Edges.ListTo(c.ctx, EdgeEndpointClaim, id)
			}
			if err != nil {
				return nil, fmt.Errorf("consolidate: links of %s: %w", id, err)
			}
			for _, e := range edges {
				if e.EdgeType == edgeJudged {
					c.sawJudged = true
					continue
				}
				l, ok := linkOf(e)
				if !ok || e.FromType != EdgeEndpointClaim || e.ToType != EdgeEndpointClaim {
					continue
				}
				key := l.typ + "|" + l.a + "|" + l.b
				if l.typ == LinkDuplicates || l.typ == LinkComplements || l.typ == LinkContradicts {
					if l.b < l.a {
						key = l.typ + "|" + l.b + "|" + l.a
					}
				}
				if seen[key] {
					continue
				}
				if !c.admit(l.a, l.conflicting()) || !c.admit(l.b, l.conflicting()) {
					continue
				}
				seen[key] = true
				links = append(links, l)
			}
		}
	}
	return links, nil
}

// admit makes sure claim id is a candidate, reading its object when it is
// not; false when the viewer cannot see it or its object is outside scope.
func (c *collector) admit(id string, conflict bool) bool {
	ref, err := storage.ParseNodeID(id)
	if err != nil || ref.NodeType != storage.NodeTypeClaim {
		return false
	}
	if !c.allowed(ref.ObjectID) {
		return false
	}
	if c.cands[id] != nil {
		return true
	}
	o, err := c.getObject(ref.ObjectID)
	if err != nil || o == nil {
		return false
	}
	if !conflict && len(c.cands) >= c.lim.Candidates {
		c.addTrunc(TruncCandidates)
		return false
	}
	for _, cl := range o.Claims() {
		if cl.ID != id {
			continue
		}
		if c.d.Restricted && claimClassed(o, id) {
			return false
		}
		var score float64
		if s, ok := c.seed[o.ID]; ok {
			score = c.seedWeight(s)
		}
		c.cands[id] = &cand{claim: cl, obj: o, objScore: score, entityW: 0.2}
		c.order = append(c.order, id)
		return true
	}
	return false
}

// linkOf reads an edge as a claim link; inverses are flipped so the
// result reads in the canonical direction.
func linkOf(e *storage.Edge) (link, bool) {
	switch e.EdgeType {
	case LinkDuplicates, LinkComplements, LinkContradicts, LinkSupersedes:
		return link{a: e.FromID, b: e.ToID, typ: e.EdgeType}, true
	case LinkSupersededBy:
		return link{a: e.ToID, b: e.FromID, typ: LinkSupersedes}, true
	case LinkContradictedBy:
		return link{a: e.ToID, b: e.FromID, typ: LinkContradicts}, true
	}
	return link{}, false
}

// maxNamedCandidates is how many seed entities, best first, are tested for
// being named by the query: each costs a read of its labels.
const maxNamedCandidates = 30

// namedShare is the share of a label's words the query must hold.
const namedShare = 0.5

// namedBy reports whether a label of the entity is the query's: at least
// half of its content words are words of the query.
func (c *collector) namedBy(labels []storage.EntityLabel) bool {
	for _, l := range labels {
		if l.Kind == storage.LabelKindFormer {
			continue
		}
		var words []string
		for _, w := range ftsq.Tokenize(l.Label) {
			if !doclang.IsFunctionWord(w) {
				words = append(words, entitylabel.Norm(w))
			}
		}
		matched := 0
		for _, w := range words {
			if _, ok := c.qterms[w]; ok {
				matched++
			}
		}
		if len(words) > 0 && float64(matched)/float64(len(words)) >= namedShare {
			return true
		}
	}
	return false
}

// seedSaysAbout reports whether a seed object says enough about the
// entity (aboutClaims, aboutMentions): an entity whose name the query
// shares is the query's only when the documents the search found are about
// it, so a common word that names a concept does not make one.
func (c *collector) seedSaysAbout(e *setEntity) bool {
	names := labelNorms(e.labels)
	for _, s := range c.in.Seed {
		if s.Object == nil || !c.allowed(s.Object.ID) {
			continue
		}
		if c.saysEnoughAbout(s.Object, e, names) {
			return true
		}
	}
	return false
}

// aboutClaims and aboutMentions are how much of an object makes it about
// an entity: that many claims about it, or its name that many times in
// the text. An object that mentions the entity once, in passing, is not.
const (
	aboutClaims   = 2
	aboutMentions = 3
)

// markAbout marks the objects that are about an entity the query names:
// among those with a claim about it and those that mention it, the ones
// that say enough about it (aboutClaims, aboutMentions).
func (c *collector) markAbout(e *setEntity, withClaims []*storage.KnowledgeObject) error {
	seen := map[string]bool{}
	var ids []string
	for _, o := range withClaims {
		if !seen[o.ID] {
			seen[o.ID] = true
			ids = append(ids, o.ID)
		}
	}
	for _, m := range e.members {
		edges, err := c.d.Edges.ListTo(c.ctx, storage.EdgeEndpointEntity, entityURIPrefix+m)
		if err != nil {
			return fmt.Errorf("consolidate: objects mentioning %s: %w", m, err)
		}
		for _, ed := range edges {
			if ed.EdgeType == storage.EdgeTypeMentions && c.allowed(ed.FromID) && !seen[ed.FromID] && len(ids) < maxPassageObjects*2 {
				seen[ed.FromID] = true
				ids = append(ids, ed.FromID)
			}
		}
	}
	names := labelNorms(e.labels)
	for _, id := range ids {
		o, err := c.getObject(id)
		if err != nil {
			return err
		}
		if o != nil && c.saysEnoughAbout(o, e, names) {
			c.aboutLinked[id] = true
		}
	}
	return nil
}

// labelNorms are the match keys of the labels of an entity still in use.
func labelNorms(labels []storage.EntityLabel) []string {
	var out []string
	for _, l := range labels {
		if l.Kind != storage.LabelKindFormer && l.Norm != "" {
			out = append(out, l.Norm)
		}
	}
	return out
}

// saysEnoughAbout reports whether o has aboutClaims claims about e or
// carries a name of it aboutMentions times.
func (c *collector) saysEnoughAbout(o *storage.KnowledgeObject, e *setEntity, names []string) bool {
	n := 0
	for _, cl := range o.Claims() {
		for _, m := range e.members {
			if containsStr(cl.Entities, m) {
				n++
				break
			}
		}
	}
	if n >= aboutClaims {
		return true
	}
	text := " " + entitylabel.Norm(objectText(o)) + " "
	for _, name := range names {
		if mentionsEnough(strings.Count(text, " "+name+" "), len(name), len(text)) {
			return true
		}
	}
	return false
}

// minDensity is the share of a text a name must fill, with its repeats, to
// make a short note about what it names: a two-line site memo that says
// "Aulnes footbridge" once is about it, a long article that says it once
// is not.
const minDensity = 0.01

// mentionsEnough reports whether a name written count times, nameLen
// bytes long, makes a text of textLen bytes about it.
func mentionsEnough(count, nameLen, textLen int) bool {
	if count >= aboutMentions {
		return true
	}
	return count > 0 && textLen > 0 && float64(count*nameLen)/float64(textLen) >= minDensity
}

// markStrongSeed marks the seed objects both legs of the search returned
// (the words of the query and its meaning, which holds across languages,
// agree that they are about it) and that name what the query names: when
// the query names entities, a label of one of them, in any language, has
// most of its words in the object's text.
func (c *collector) markStrongSeed() {
	var anchors [][]string
	for _, e := range c.ents {
		if e.hub || (!e.linked && !e.named) {
			continue
		}
		for _, l := range e.labels {
			if l.Kind == storage.LabelKindFormer {
				continue
			}
			var words []string
			for _, w := range ftsq.Tokenize(l.Label) {
				if !doclang.IsFunctionWord(w) {
					words = append(words, entitylabel.Norm(w))
				}
			}
			if len(words) > 0 {
				anchors = append(anchors, words)
			}
		}
	}
	for _, s := range c.in.Seed {
		if s.Object == nil || !c.allowed(s.Object.ID) {
			continue
		}
		// With entities named, an object either leg returned is about the
		// query when its text holds their names; with none, both legs must
		// agree.
		if len(anchors) == 0 && !s.BothLegs {
			continue
		}
		if len(anchors) == 0 || c.holdsAnchor(s.Object, anchors) {
			c.aboutLinked[s.Object.ID] = true
		}
	}
}

// holdsAnchor reports whether the text of o is about a named entity under
// one of its labels, in any language: at least half of the label's words
// are in the text and they occur aboutMentions times in all, so a passing
// mention does not make an object about it.
func (c *collector) holdsAnchor(o *storage.KnowledgeObject, anchors [][]string) bool {
	count := map[string]int{}
	text := entitylabel.Norm(objectText(o))
	for _, w := range strings.Fields(text) {
		count[w]++
	}
	for _, words := range anchors {
		matched, occurrences, size := 0, 0, 0
		for _, w := range words {
			if count[w] > 0 {
				matched++
				occurrences += count[w]
				size += len(w) * count[w]
			}
		}
		if float64(matched)/float64(len(words)) >= namedShare && (occurrences >= aboutMentions || (occurrences > 0 && float64(size)/float64(len(text)+1) >= minDensity)) {
			return true
		}
	}
	return false
}
