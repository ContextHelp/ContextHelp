package consolidate

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// MetaClaimsLinked is the object metadata key the claim linker sets when
// it has judged every pair of the object's claims. Link coverage is full
// only when every object of a set carries it; until the linker writes it
// the set reports partial or none.
const MetaClaimsLinked = storage.MetaClaimsLinked

// metaLinkTruncated is the object metadata key the claim linker sets when
// a bound cut its pairs.
const metaLinkTruncated = storage.MetaLinkTruncated

// ErrInvalidCursor is a cursor that is not one this builder issued.
var ErrInvalidCursor = fmt.Errorf("invalid cursor")

// Build reads the knowledge set of the input through the viewer's stores.
func Build(ctx context.Context, d Deps, in Input) (*KnowledgeSet, error) {
	lim := in.Limits.WithDefaults()
	page, err := parseCursor(in.Cursor)
	if err != nil {
		return nil, err
	}
	if in.AllowedObjects != nil && len(in.AllowedObjects) == 0 {
		return emptyKnowledgeSet(in.Query, in.Language), nil
	}
	c := newCollector(ctx, d, in, lim)
	terms := newTermSet(in.Query, LabelTexts(in.Linked))
	c.qterms = newTermSet(in.Query, nil)

	links, err := c.collect(terms)
	if err != nil {
		return nil, err
	}
	passageMembers, objectsOnly, err := c.passageMembers(terms)
	if err != nil {
		return nil, err
	}

	stmts := buildStatements(c, links, terms, in.Language, passageMembers)
	memberOf := map[string]*stmt{}
	for _, s := range stmts {
		s.onTopic = c.aboutLinked[primaryObject(s)]
		s.OnTopic = s.onTopic
		for _, m := range s.members {
			memberOf[m.id] = s
		}
	}
	units, threads := buildUnits(stmts, links, memberOf)
	sort.SliceStable(units, func(i, j int) bool {
		if units[i].score != units[j].score {
			return units[i].score > units[j].score
		}
		return units[i].id < units[j].id
	})

	set := &KnowledgeSet{Query: in.Query, Language: in.Language, Statements: []Statement{}}
	pageUnits, next, overflow, cut := paginate(units, lim, page)
	set.Next = next
	for _, u := range pageUnits {
		for _, s := range u.stmts {
			set.Statements = append(set.Statements, publish(s, lim))
		}
	}
	for _, t := range threads {
		if onPage(pageUnits, t.ID) {
			set.Threads = append(set.Threads, t)
		}
	}
	set.Facets = facets(stmts)
	set.Entities = c.entityRefs(in.Language)
	if set.Entities == nil {
		set.Entities = []EntityRef{}
	}
	set.Coverage = c.coverage(stmts, set, links, objectsOnly, overflow, cut)
	return set, nil
}

func emptyKnowledgeSet(query, lang string) *KnowledgeSet {
	return &KnowledgeSet{
		Query:      query,
		Language:   lang,
		Entities:   []EntityRef{},
		Statements: []Statement{},
		Facets:     Facets{Entities: map[string]int{}, Languages: map[string]int{}, Years: map[string]int{}},
		Coverage:   Coverage{Basis: CoverageObjectsOnly, LinkCoverage: LinkCoverageNone, Languages: map[string]int{}},
	}
}

func newCollector(ctx context.Context, d Deps, in Input, lim Limits) *collector {
	c := &collector{
		ctx: ctx, d: d, in: in, lim: lim,
		seed: map[string]SeedObject{}, cands: map[string]*cand{},
		objs: map[string]*storage.KnowledgeObject{}, hidden: map[string]bool{}, aboutLinked: map[string]bool{},
	}
	for _, s := range in.Seed {
		if s.Object == nil || !c.allowed(s.Object.ID) {
			continue
		}
		c.seed[s.Object.ID] = s
		if s.Score > c.maxSeed {
			c.maxSeed = s.Score
		}
	}
	return c
}

func (c *collector) collect(terms termSet) ([]link, error) {
	if !c.d.Entitled {
		for _, s := range c.in.Seed {
			c.keep(s.Object)
		}
		return nil, nil
	}
	if err := c.buildEntities(); err != nil {
		return nil, err
	}
	if err := c.expand(terms); err != nil {
		return nil, err
	}
	return c.followLinks()
}

// passageMembers are the passages of objects whose claims do not cover
// the query: seed objects and objects mentioning a set entity that have
// no claim, and objects whose claim layer an extraction cap cut.
func (c *collector) passageMembers(terms termSet) ([]member, int, error) {
	pool := map[string]*storage.KnowledgeObject{}
	var order []string
	add := func(o *storage.KnowledgeObject) {
		if o == nil || pool[o.ID] != nil {
			return
		}
		pool[o.ID] = o
		order = append(order, o.ID)
	}
	for _, s := range c.in.Seed {
		if s.Object == nil || !c.allowed(s.Object.ID) {
			continue
		}
		if o := c.objs[s.Object.ID]; o != nil {
			add(o)
		}
	}
	if c.d.Entitled {
		if err := c.mentioningObjects(add, &order); err != nil {
			return nil, 0, err
		}
	}
	var out []member
	only := 0
	for _, id := range order {
		o := pool[id]
		covered := c.coveredRanges(o)
		need, figures, room := c.minHits(), false, maxPassagesPerObject
		if c.aboutLinked[o.ID] || !c.d.Entitled {
			need, figures = 1, c.aboutLinked[o.ID]
		}
		if c.aboutLinked[o.ID] {
			room = maxPassagesOnTopic
		}
		ps := passages(o, terms, covered, need, figures, room)
		if len(ps) == 0 {
			continue
		}
		var score float64
		if s, ok := c.seed[o.ID]; ok {
			score = c.seedWeight(s)
		}
		about := 0.0
		if c.aboutLinked[o.ID] {
			about = 0.5
		}
		for _, ev := range ps {
			out = append(out, member{
				id: "passage:" + o.ID + ":" + strconv.Itoa(ev.QuoteStart), ev: ev, text: ev.Quote,
				score: memberScore(score, terms.hits(ev.Quote), about, ev.Quote),
			})
		}
		only++
	}
	return out, only, nil
}

func (c *collector) coveredRanges(o *storage.KnowledgeObject) [][2]int {
	var covered [][2]int
	for _, id := range c.order { // what the set already quotes from o
		if k := c.cands[id]; k.obj.ID == o.ID {
			covered = append(covered, [2]int{k.claim.QuoteStart, k.claim.QuoteEnd})
		}
	}
	if c.d.Restricted { // a classed claim's passage stays withheld
		for _, k := range o.Claims() {
			if claimClassed(o, k.ID) {
				covered = append(covered, [2]int{k.QuoteStart, k.QuoteEnd})
			}
		}
	}
	return covered
}

// maxPassageObjects bounds the objects read for passages.
const maxPassageObjects = 60

// paginate selects the units of the page. Pages are built in order from
// the ranked units: a statement bound (Statements) and a per-object bound
// (PerObject) hold on each page, a unit that does not fit is left for the
// next page, and a thread is taken whole whatever its size. The cursor is
// the page number, so a page is the same on every call.
func paginate(units []*unit, lim Limits, page int) (out []*unit, next string, overflow int, cut []string) {
	rest := units
	for p := 0; ; p++ {
		taken, left, over, why := fillPage(rest, lim)
		if p == page {
			out, overflow, cut = taken, over, why
			if len(left) > 0 {
				next = "p" + strconv.Itoa(page+1)
			}
			return out, next, overflow, cut
		}
		if len(left) == 0 || len(taken) == 0 {
			return nil, "", 0, nil
		}
		rest = left
	}
}

// fillPage takes units while they fit one page.
func fillPage(units []*unit, lim Limits) (taken, left []*unit, overflow int, why []string) {
	perObject := map[string]int{}
	count := 0
	note := func(r string) {
		for _, x := range why {
			if x == r {
				return
			}
		}
		why = append(why, r)
	}
	for _, u := range units {
		n := len(u.stmts)
		isThread := u.thread != nil
		if !isThread && count+n > lim.Statements {
			left = append(left, u)
			note(TruncStatements)
			continue
		}
		if !isThread && !u.stmts[0].onTopic && perObject[primaryObject(u.stmts[0])] >= lim.PerObject {
			left = append(left, u)
			note(TruncPerObject)
			continue
		}
		if isThread && count > 0 && count+n > lim.Statements {
			left = append(left, u)
			note(TruncStatements)
			continue
		}
		taken = append(taken, u)
		count += n
		if isThread && count > lim.Statements {
			overflow += count - lim.Statements
		}
		for _, s := range u.stmts {
			perObject[primaryObject(s)]++
		}
	}
	return taken, left, overflow, why
}

func primaryObject(s *stmt) string { return s.Evidence[0].ObjectID }

func parseCursor(c string) (int, error) {
	if c == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(strings.TrimPrefix(c, "p"))
	if err != nil || !strings.HasPrefix(c, "p") || n < 0 {
		return 0, fmt.Errorf("%w %q", ErrInvalidCursor, c)
	}
	return n, nil
}

func onPage(units []*unit, threadID string) bool {
	for _, u := range units {
		if u.thread != nil && u.thread.ID == threadID {
			return true
		}
	}
	return false
}

// publish is the statement as the page carries it: evidence bounded, the
// rest counted.
func publish(s *stmt, lim Limits) Statement {
	out := s.Statement
	ev := s.Evidence
	if len(ev) > lim.Evidence {
		out.MoreEvidence = len(ev) - lim.Evidence
		ev = ev[:lim.Evidence]
	}
	out.Evidence = append([]Evidence(nil), ev...)
	return out
}

// facets count the statements of the whole set.
func facets(stmts []*stmt) Facets {
	f := Facets{Entities: map[string]int{}, Languages: map[string]int{}, Years: map[string]int{}}
	for _, s := range stmts {
		for _, e := range s.Entities {
			f.Entities[e]++
		}
		seen := map[string]bool{}
		for _, e := range s.Evidence {
			if e.Lang != "" && !seen[e.Lang] {
				seen[e.Lang] = true
				f.Languages[e.Lang]++
			}
		}
		if len(s.AsOf) >= 4 {
			f.Years[s.AsOf[:4]]++
		}
	}
	return f
}

// entityRefs labels the set's entities for the output language.
func (c *collector) entityRefs(lang string) []EntityRef {
	out := make([]EntityRef, 0, len(c.ents))
	for _, e := range c.ents {
		out = append(out, EntityRef{
			Slug: e.slug, Label: c.labelFor(e, lang), Linked: e.linked,
			Objects: e.objects, Hub: e.hub,
		})
	}
	return out
}

// labelFor picks the label an entity shows in lang: its preferred label
// in the language, any preferred one, any label, else the slug.
func (c *collector) labelFor(e *setEntity, lang string) string {
	labels := e.labels
	if len(labels) == 0 && c.d.Entities != nil {
		if ls, err := c.d.Entities.Labels(c.ctx, e.slug); err == nil {
			labels = ls
		}
	}
	best, rank := "", 99
	for _, l := range labels {
		r := 3
		switch {
		case l.Lang == lang && l.Kind == storage.LabelKindPref:
			r = 0
		case l.Lang == lang:
			r = 1
		case l.Kind == storage.LabelKindPref:
			r = 2
		}
		if l.Kind == storage.LabelKindFormer {
			r += 10
		}
		if r < rank {
			best, rank = l.Label, r
		}
	}
	if best == "" {
		return e.slug
	}
	return best
}

// coverage reports what the set reaches and what the bounds left out.
func (c *collector) coverage(stmts []*stmt, set *KnowledgeSet, links []link, objectsOnly, overflow int, cut []string) Coverage {
	cov := Coverage{
		Languages: set.Facets.Languages, Statements: len(stmts), Returned: len(set.Statements),
		Seed: len(c.seed), HubSkipped: c.hubSkipped, ObjectsOnly: objectsOnly, ThreadOverflow: overflow,
	}
	objects := map[string]bool{}
	claims := 0
	for _, s := range stmts {
		for _, m := range s.members {
			objects[m.ev.ObjectID] = true
			if m.ev.ClaimID != "" {
				claims++
			}
		}
	}
	cov.Objects, cov.Claims = len(objects), claims
	hasClaim, hasPassage := false, false
	for _, s := range stmts {
		if s.Basis == CoverageClaims {
			hasClaim = true
		} else {
			hasPassage = true
		}
	}
	switch {
	case hasClaim && hasPassage:
		cov.Basis = CoverageMixed
	case hasClaim:
		cov.Basis = CoverageClaims
	default:
		cov.Basis = CoverageObjectsOnly
	}
	for _, o := range c.objs {
		if t, _ := o.Metadata[storage.MetaClaimsTruncated].(bool); t && objects[o.ID] {
			cov.ClaimsTruncatedObjects++
		}
	}
	cov.LinkCoverage = c.linkCoverage(objects, links)
	reasons := append(append([]string(nil), c.truncated...), cut...)
	if hidden := evidenceCut(set); hidden {
		reasons = append(reasons, TruncEvidence)
	}
	cov.TruncatedBy = dedupe(reasons)
	cov.Truncated = len(cov.TruncatedBy) > 0 || set.Next != ""
	if set.Next != "" && !containsStr(cov.TruncatedBy, TruncStatements) && !containsStr(cov.TruncatedBy, TruncPerObject) {
		cov.TruncatedBy = append(cov.TruncatedBy, TruncStatements)
	}
	return cov
}

func evidenceCut(set *KnowledgeSet) bool {
	for _, s := range set.Statements {
		if s.MoreEvidence > 0 {
			return true
		}
	}
	return false
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// linkCoverage says how far claim links reach the set: none when no link
// and no verdict marker of the linker touches its claims, full when every object with claims carries the
// linker's completion mark and none was cut, otherwise partial.
func (c *collector) linkCoverage(objects map[string]bool, links []link) string {
	if len(links) == 0 && !c.sawJudged {
		return LinkCoverageNone
	}
	for id := range objects {
		o := c.objs[id]
		if o == nil || len(o.Claims()) == 0 {
			continue
		}
		if cut, _ := o.Metadata[metaLinkTruncated].(bool); cut {
			return LinkCoveragePartial
		}
		if done, _ := o.Metadata[MetaClaimsLinked].(bool); !done {
			return LinkCoveragePartial
		}
	}
	return LinkCoverageFull
}

// mentioningObjects feeds add the objects that mention a set entity, up
// to maxPassageObjects in all.
func (c *collector) mentioningObjects(add func(*storage.KnowledgeObject), order *[]string) error {
	for _, e := range c.ents {
		if e.hub {
			continue
		}
		for _, m := range e.members {
			edges, err := c.d.Edges.ListTo(c.ctx, storage.EdgeEndpointEntity, entityURIPrefix+m)
			if err != nil {
				return fmt.Errorf("consolidate: objects mentioning %s: %w", m, err)
			}
			for _, ed := range edges {
				if ed.EdgeType != storage.EdgeTypeMentions || !c.allowed(ed.FromID) {
					continue
				}
				if len(*order) >= maxPassageObjects {
					return nil
				}
				o, err := c.getObject(ed.FromID)
				if err != nil {
					return err
				}
				add(o)
			}
		}
	}
	return nil
}
