package consolidate

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// unionFind groups ids.
type unionFind struct{ parent map[string]string }

func newUnionFind() *unionFind { return &unionFind{parent: map[string]string{}} }

func (u *unionFind) find(x string) string {
	if _, ok := u.parent[x]; !ok {
		u.parent[x] = x
	}
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]]
		x = u.parent[x]
	}
	return x
}

func (u *unionFind) union(a, b string) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	// The smaller id roots the group, so the root is stable.
	if rb < ra {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
}

// member is one source of a statement: a claim or a passage.
type member struct {
	id       string // claim id, or "passage:<object>:<start>"
	ev       Evidence
	text     string
	kind     string
	entities []string
	score    float64 // this source's own score
}

// stmt is a statement before it is bounded.
type stmt struct {
	Statement
	members []member
	objects map[string]bool
	about   float64
	// onTopic is true when the statement's first source is an object the
	// query is about: the per-object bound does not cut such an object.
	onTopic bool
}

// unit is what the page bounds select: a statement, or a whole thread.
type unit struct {
	id     string
	score  float64
	stmts  []*stmt
	thread *Thread
}

// statementID names a statement by the sources it merges.
func statementID(ids []string) string {
	s := append([]string(nil), ids...)
	sort.Strings(s)
	sum := sha256.Sum256([]byte(strings.Join(s, "\x00")))
	return "s_" + hex.EncodeToString(sum[:6])
}

// buildStatements merges the candidates into statements: claims joined by
// a duplicates link, or stating the same quote, are one statement with
// each source as evidence.
func buildStatements(cs *collector, links []link, terms termSet, lang string, passageMembers []member) []*stmt {
	uf := newUnionFind()
	byKey := map[string]string{}
	members := map[string]member{}
	sents := map[string][]sentence{}
	spans := map[string][]runeTimeSpan{}
	for _, id := range cs.order {
		c := cs.cands[id]
		uf.find(id)
		asOf := c.claim.AsOf
		if c.claim.AsOfBasis == storage.ClaimBasisCapture {
			asOf = "" // when it was captured says nothing of when it held
		}
		m := member{
			id: id, text: c.claim.Proposition, kind: c.claim.Kind, entities: c.claim.Entities,
			ev: Evidence{
				ObjectID: c.obj.ID, ClaimID: id, Quote: c.claim.Quote,
				QuoteStart: c.claim.QuoteStart, QuoteEnd: c.claim.QuoteEnd,
				Lang: c.claim.Lang, AsOf: asOf, Title: objectTitle(c.obj),
			},
		}
		if _, ok := sents[c.obj.ID]; !ok {
			sents[c.obj.ID] = sentences(objectText(c.obj))
		}
		if _, ok := spans[c.obj.ID]; !ok {
			spans[c.obj.ID] = transcriptSpans(c.obj)
		}
		applyTimestamp(&m.ev, spans[c.obj.ID])
		m.ev.Context, m.ev.ContextStart, m.ev.ContextEnd = contextOf(sents[c.obj.ID], c.claim.QuoteStart, c.claim.QuoteEnd)
		m.score = memberScore(c.objScore, terms.hits(c.claim.Proposition+" "+c.claim.Quote), c.entityW, c.claim.Quote)
		members[id] = m
		if k := c.claim.StableKey; k != "" {
			if first, ok := byKey[k]; ok {
				uf.union(first, id)
			} else {
				byKey[k] = id
			}
		}
	}
	for _, l := range links {
		if l.typ == LinkDuplicates {
			uf.union(l.a, l.b)
		}
	}
	for _, p := range passageMembers {
		members[p.id] = p
		uf.find(p.id)
		k := entitylabel.Norm(p.ev.Quote)
		if first, ok := byKey["q:"+k]; ok && k != "" {
			uf.union(first, p.id)
		} else {
			byKey["q:"+k] = p.id
		}
	}
	groups := map[string][]string{}
	ids := make([]string, 0, len(members))
	for id := range members {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		r := uf.find(id)
		groups[r] = append(groups[r], id)
	}
	roots := make([]string, 0, len(groups))
	for r := range groups {
		roots = append(roots, r)
	}
	sort.Strings(roots)
	out := make([]*stmt, 0, len(roots))
	for _, r := range roots {
		out = append(out, makeStatement(groups[r], members, lang))
	}
	return out
}

// figureBonus lifts a statement that holds a number or a date: the facts
// a reader looks for are mostly figures, and a page is bounded.
const figureBonus = 0.05

func memberScore(objScore float64, hits int, entityW float64, text string) float64 {
	s := 0.2*objScore + 0.5*overlap(hits) + 0.15*entityW
	if hasFigure(text) {
		s += figureBonus
	}
	return s
}

// makeStatement assembles one statement from its sources. The
// representative is the source in the output language when there is one,
// else the best scored.
func makeStatement(ids []string, members map[string]member, lang string) *stmt {
	ms := make([]member, 0, len(ids))
	for _, id := range ids {
		ms = append(ms, members[id])
	}
	sort.SliceStable(ms, func(i, j int) bool {
		li, lj := ms[i].ev.Lang == lang, ms[j].ev.Lang == lang
		if li != lj {
			return li
		}
		if ms[i].score != ms[j].score {
			return ms[i].score > ms[j].score
		}
		return ms[i].id < ms[j].id
	})
	rep := ms[0]
	s := &stmt{members: ms, objects: map[string]bool{}}
	s.Text, s.Kind, s.Lang, s.AsOf = rep.text, rep.kind, rep.ev.Lang, rep.ev.AsOf
	s.Basis = CoverageClaims
	if rep.ev.ClaimID == "" {
		s.Basis = CoverageObjectsOnly
	}
	ents := map[string]bool{}
	var best float64
	for _, m := range ms {
		s.objects[m.ev.ObjectID] = true
		for _, e := range m.entities {
			ents[e] = true
		}
		best = math.Max(best, m.score)
		if s.AsOf == "" {
			s.AsOf = m.ev.AsOf
		}
	}
	for e := range ents {
		s.Entities = append(s.Entities, e)
	}
	sort.Strings(s.Entities)
	s.about = best
	s.Score = round(best + 0.1*math.Min(1, math.Log(1+float64(len(s.objects)))/math.Log(4)))
	all := make([]Evidence, 0, len(ms))
	for _, m := range ms {
		all = append(all, m.ev)
	}
	s.Evidence = all
	ids2 := make([]string, len(ms))
	for i, m := range ms {
		ids2[i] = m.id
	}
	s.ID = statementID(ids2)
	return s
}

// contextOf is the sentence of the object that holds the quote at
// [start, end), when it holds more than the quote and is not longer than a
// passage; otherwise nothing.
func contextOf(sents []sentence, start, end int) (string, int, int) {
	for _, s := range sents {
		if s.start <= start && end <= s.end {
			if (s.end-s.start) <= end-start || s.end-s.start > maxPassageRunes {
				return "", 0, 0
			}
			return s.text, s.start, s.end
		}
	}
	return "", 0, 0
}

func round(f float64) float64 { return math.Round(f*1e4) / 1e4 }

// buildUnits groups statements into units: a statement alone, or a thread
// of statements linked by supersedes or contradicts. Threads are never
// split, so the bounds act on units.
func buildUnits(stmts []*stmt, links []link, memberOf map[string]*stmt) ([]*unit, []Thread) {
	uf := newUnionFind()
	for _, s := range stmts {
		uf.find(s.ID)
	}
	var sls []stmtLink
	for _, l := range links {
		if !l.conflicting() {
			continue
		}
		a, b := memberOf[l.a], memberOf[l.b]
		if a == nil || b == nil || a == b {
			continue
		}
		uf.union(a.ID, b.ID)
		sls = append(sls, stmtLink{a.ID, b.ID, l.typ})
	}
	byRoot := map[string][]*stmt{}
	for _, s := range stmts {
		r := uf.find(s.ID)
		byRoot[r] = append(byRoot[r], s)
	}
	roots := make([]string, 0, len(byRoot))
	for r := range byRoot {
		roots = append(roots, r)
	}
	sort.Strings(roots)
	var units []*unit
	var threads []Thread
	for _, r := range roots {
		group := byRoot[r]
		if len(group) == 1 {
			units = append(units, &unit{id: group[0].ID, score: group[0].Score, stmts: group})
			continue
		}
		th := makeThread(group, sls2links(sls, group))
		for _, s := range group {
			s.Thread = th.ID
		}
		orderThread(group, &th)
		best := 0.0
		for _, s := range group {
			best = math.Max(best, s.Score)
		}
		threads = append(threads, th)
		t := th
		units = append(units, &unit{id: th.ID, score: round(best + 0.05), stmts: group, thread: &t})
	}
	return units, threads
}

// stmtLink is a conflict link between two statements.
type stmtLink struct{ a, b, typ string }

func sls2links(sls []stmtLink, group []*stmt) []ThreadLink {
	in := map[string]bool{}
	for _, s := range group {
		in[s.ID] = true
	}
	var out []ThreadLink
	seen := map[ThreadLink]bool{}
	for _, x := range sls {
		if !in[x.a] || !in[x.b] {
			continue
		}
		tl := ThreadLink{From: x.a, To: x.b, Type: x.typ}
		if x.typ == LinkContradicts && tl.To < tl.From {
			tl.From, tl.To = tl.To, tl.From
		}
		if !seen[tl] {
			seen[tl] = true
			out = append(out, tl)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		if out[i].To != out[j].To {
			return out[i].To < out[j].To
		}
		return out[i].Type < out[j].Type
	})
	return out
}

func makeThread(group []*stmt, links []ThreadLink) Thread {
	ids := make([]string, len(group))
	for i, s := range group {
		ids[i] = s.ID
	}
	th := Thread{ID: "t_" + statementID(ids)[2:], Kind: ThreadUpdate, Links: links}
	for _, l := range links {
		if l.Type == LinkContradicts {
			th.Kind = ThreadConflict
		}
	}
	return th
}

// orderThread orders a thread's statements and fills its dates. An update
// thread lists the current statement (the one nothing supersedes) first;
// otherwise statements go by date, undated last.
func orderThread(group []*stmt, th *Thread) {
	superseded := map[string]bool{}
	for _, l := range th.Links {
		if l.Type == LinkSupersedes {
			superseded[l.To] = true
		}
	}
	sort.SliceStable(group, func(i, j int) bool {
		si, sj := superseded[group[i].ID], superseded[group[j].ID]
		if si != sj {
			return !si
		}
		di, dj := group[i].AsOf, group[j].AsOf
		if (di == "") != (dj == "") {
			return di != ""
		}
		if di != dj {
			if th.Kind == ThreadUpdate {
				return di > dj
			}
			return di < dj
		}
		return group[i].ID < group[j].ID
	})
	th.Statements = th.Statements[:0]
	var dates []string
	for _, s := range group {
		th.Statements = append(th.Statements, s.ID)
		if th.Kind == ThreadUpdate {
			s.Role = RoleSuperseded
			if !superseded[s.ID] {
				s.Role = RoleCurrent
			}
		}
		if s.AsOf != "" {
			dates = append(dates, s.AsOf)
		}
	}
	th.Dates = dates
}
