package storagetest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// StanceConformance checks the stance contract of a driver: Create
// writes the stance and version 1, Update leaves the stance alone and
// bumps the version, SetStance changes the stance with one history entry
// per change (none for a no-op), honours IfVersion, and the history goes
// with the object. StanceCounts counts the matching objects per stance
// (StanceCountsBySQL also those under a predicate, objects without one
// under the empty stance, its bound arguments ahead of the filter's)
// and Sort "stance" orders by it, agree first,
// objects without one last; a restricted viewer's store refuses them.
func StanceConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	f := &stanceFixture{drv: drv, objs: drv.Objects(), ctx: context.Background(), at: fixtureTime()}
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *stanceFixture)
	}{
		{"create writes stance and version 1", stanceCreate},
		{"update keeps the stance and bumps the version", stanceUpdate},
		{"set stance appends history once per change", stanceSetHistory},
		{"unchanged stance reports no change", stanceUnchanged},
		{"if version", stanceIfVersion},
		{"missing object", stanceMissing},
		{"job carries its stance", stanceJob},
		{"history deleted with the object", stanceDeleteHistory},
		{"stance counts group the matching objects", stanceCounts},
		{"stance counts by sql group the predicate's objects", stanceCountsBySQL},
		{"stance counts by sql bind the predicate's arguments before the filter's", stanceCountsBoundArgs},
		{"stance spread by mention equals the stance searches' totals", stanceSpreadSearchParity},
		{"sort by stance", stanceSort},
		{"restricted viewer neither counts nor sorts by stance", stanceRestricted},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.run(t, f) })
	}
}

// stanceFixture is the driver and clock StanceConformance's cases share;
// the cases run in order and later ones read objects earlier ones store.
type stanceFixture struct {
	drv  storage.StorageDriver
	objs storage.ObjectStore
	ctx  context.Context
	at   time.Time
}

func (f *stanceFixture) create(t *testing.T, id string, s *storage.Stance) {
	t.Helper()
	if err := f.objs.Create(f.ctx, &storage.KnowledgeObject{
		ID: id, Type: "note", RawContent: "stance " + id, Status: "active",
		ContentHash: "sha256:" + id, Stance: s, CreatedAt: f.at, UpdatedAt: f.at,
	}); err != nil {
		t.Fatalf("Create: %v", err)
	}
}

func (f *stanceFixture) load(t *testing.T, id string) *storage.KnowledgeObject {
	t.Helper()
	o, err := f.objs.Get(f.ctx, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	return o
}

func (f *stanceFixture) history(t *testing.T, id string) []storage.StanceChange {
	t.Helper()
	h, err := f.objs.StanceHistory(f.ctx, id)
	if err != nil {
		t.Fatalf("StanceHistory: %v", err)
	}
	return h
}

// stanceCreate checks Create writes the stance and version 1, no history.
func stanceCreate(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	f.create(t, "st-create", &agree)
	got := f.load(t, "st-create")
	if !storage.SameStance(got.Stance, &agree) || got.Version != 1 {
		t.Fatalf("stance %v version %d, want agree 1", got.Stance, got.Version)
	}
	f.create(t, "st-none", nil)
	if got := f.load(t, "st-none"); got.Stance != nil {
		t.Errorf("no stance read back as %q", *got.Stance)
	}
	if h := f.history(t, "st-create"); len(h) != 0 {
		t.Errorf("create recorded history %+v", h)
	}
}

// stanceUpdate checks Update leaves the stance alone and bumps the version.
func stanceUpdate(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	o := f.load(t, "st-create")
	o.Stance = nil
	o.RawContent = "stance edited"
	if err := f.objs.Update(f.ctx, o); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got := f.load(t, "st-create")
	if !storage.SameStance(got.Stance, &agree) {
		t.Errorf("Update changed the stance to %v", got.Stance)
	}
	if got.Version != o.Version+1 {
		t.Errorf("version %d after update of %d", got.Version, o.Version)
	}
}

// stanceSetHistory checks SetStance appends one history entry per change.
func stanceSetHistory(t *testing.T, f *stanceFixture) {
	agree, neutral := storage.StanceAgree, storage.StanceNeutral
	f.create(t, "st-set", nil)
	steps := []*storage.Stance{&agree, &agree, &neutral, nil}
	for i, next := range steps {
		if _, err := f.objs.SetStance(f.ctx, "st-set", storage.StanceUpdate{Next: next, By: "prn_a", At: f.at.Add(time.Duration(i+1) * time.Minute)}); err != nil {
			t.Fatalf("SetStance %d: %v", i, err)
		}
	}
	got := f.load(t, "st-set")
	if got.Stance != nil {
		t.Errorf("stance %q after clear", *got.Stance)
	}
	// Three changes (the repeated agree is none): version 1 + 3.
	if got.Version != 4 {
		t.Errorf("version %d, want 4", got.Version)
	}
	if !got.UpdatedAt.Equal(f.at.Add(4 * time.Minute)) {
		t.Errorf("updated_at %v, want the last change's time", got.UpdatedAt)
	}
	h := f.history(t, "st-set")
	want := []struct{ prev, next *storage.Stance }{{nil, &agree}, {&agree, &neutral}, {&neutral, nil}}
	if len(h) != len(want) {
		t.Fatalf("history %+v, want %d entries", h, len(want))
	}
	for i, w := range want {
		if !storage.SameStance(h[i].Previous, w.prev) || !storage.SameStance(h[i].Next, w.next) || h[i].Principal != "prn_a" {
			t.Errorf("entry %d = %+v, want %v -> %v by prn_a", i, h[i], w.prev, w.next)
		}
	}
	if !h[0].ChangedAt.Equal(f.at.Add(time.Minute)) {
		t.Errorf("first change at %v", h[0].ChangedAt)
	}
}

// stanceUnchanged checks setting the same stance reports no change.
func stanceUnchanged(t *testing.T, f *stanceFixture) {
	neutral := storage.StanceNeutral
	f.create(t, "st-same", &neutral)
	changed, err := f.objs.SetStance(f.ctx, "st-same", storage.StanceUpdate{Next: &neutral, At: f.at})
	if err != nil || changed {
		t.Fatalf("SetStance(same) = %v, %v; want false, nil", changed, err)
	}
	if got := f.load(t, "st-same"); got.Version != 1 {
		t.Errorf("no-op bumped version to %d", got.Version)
	}
}

// stanceIfVersion checks a stale IfVersion is refused and writes nothing.
func stanceIfVersion(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	f.create(t, "st-if", nil)
	if _, err := f.objs.SetStance(f.ctx, "st-if", storage.StanceUpdate{Next: &agree, At: f.at, IfVersion: 2}); !errors.Is(err, storage.ErrObjectChanged) {
		t.Fatalf("stale IfVersion = %v, want ErrObjectChanged", err)
	}
	if got := f.load(t, "st-if"); got.Stance != nil || len(f.history(t, "st-if")) != 0 {
		t.Fatalf("refused write landed: %v", got.Stance)
	}
	if _, err := f.objs.SetStance(f.ctx, "st-if", storage.StanceUpdate{Next: &agree, At: f.at, IfVersion: 1}); err != nil {
		t.Fatalf("current IfVersion: %v", err)
	}
}

// stanceMissing checks SetStance on a missing object is ErrNotFound.
func stanceMissing(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	if _, err := f.objs.SetStance(f.ctx, "st-missing", storage.StanceUpdate{Next: &agree, At: f.at}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("SetStance(missing) = %v, want ErrNotFound", err)
	}
}

// stanceJob checks a job round-trips its stance.
func stanceJob(t *testing.T, f *stanceFixture) {
	job := &storage.Job{ID: "st-job", Type: "ingest:text", Status: storage.JobPending, Payload: "x",
		UserStance: storage.StanceLeanDisagree, CreatedAt: f.at, UpdatedAt: f.at}
	if err := f.drv.Jobs().Create(f.ctx, job); err != nil {
		t.Fatalf("create job: %v", err)
	}
	got, err := f.drv.Jobs().Get(f.ctx, "st-job")
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.UserStance != storage.StanceLeanDisagree {
		t.Errorf("job stance %q", got.UserStance)
	}
}

// stanceDeleteHistory checks the history goes with the object.
func stanceDeleteHistory(t *testing.T, f *stanceFixture) {
	agree := storage.StanceAgree
	f.create(t, "st-del", nil)
	if _, err := f.objs.SetStance(f.ctx, "st-del", storage.StanceUpdate{Next: &agree, At: f.at}); err != nil {
		t.Fatalf("SetStance: %v", err)
	}
	if err := f.objs.Delete(f.ctx, "st-del"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if h := f.history(t, "st-del"); len(h) != 0 {
		t.Errorf("history outlived the object: %+v", h)
	}
}

// stanceCounts checks StanceCounts groups the matching objects.
func stanceCounts(t *testing.T, f *stanceFixture) {
	seedStanceRanks(t, f.drv, f.at)
	got, err := f.objs.StanceCounts(f.ctx, storage.ObjectFilter{Type: stanceRankType})
	if err != nil {
		t.Fatalf("StanceCounts: %v", err)
	}
	want := map[storage.Stance]int{storage.StanceAgree: 2, storage.StanceNeutral: 1, storage.StanceDisagree: 1}
	if len(got) != len(want) {
		t.Fatalf("counts %v, want %v", got, want)
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("counts[%s] = %d, want %d (all %v)", k, got[k], n, got)
		}
	}
	inbox, err := f.objs.StanceCounts(f.ctx, storage.ObjectFilter{Type: stanceRankType, Status: "inbox"})
	if err != nil {
		t.Fatalf("StanceCounts(inbox): %v", err)
	}
	if len(inbox) != 1 || inbox[storage.StanceLeanDisagree] != 1 {
		t.Errorf("inbox counts %v, want lean-disagree 1", inbox)
	}
}

// stanceCountsBySQL checks StanceCountsBySQL groups the objects
// ListBySQL would match, those without a stance under the empty stance,
// so the counts sum to ListBySQL's total.
func stanceCountsBySQL(t *testing.T, f *stanceFixture) {
	filter := storage.ObjectFilter{Type: stanceRankType}
	got, err := f.objs.StanceCountsBySQL(f.ctx, "1 = 1", nil, filter)
	if err != nil {
		t.Fatalf("StanceCountsBySQL: %v", err)
	}
	want := map[storage.Stance]int{storage.StanceAgree: 2, storage.StanceNeutral: 1, storage.StanceDisagree: 1, "": 1}
	if !maps.Equal(got, want) {
		t.Errorf("counts %v, want %v", got, want)
	}
	_, total, err := f.objs.ListBySQL(f.ctx, "1 = 1", nil, filter)
	if err != nil {
		t.Fatalf("ListBySQL: %v", err)
	}
	sum := 0
	for _, n := range got {
		sum += n
	}
	if sum != total {
		t.Errorf("counts sum to %d, ListBySQL total %d", sum, total)
	}
	// The predicate narrows; the filter's status scope still applies.
	narrowed, err := f.objs.StanceCountsBySQL(f.ctx, "stance IS NULL OR stance = 'agree' OR stance = 'lean-disagree'", nil, filter)
	if err != nil {
		t.Fatalf("StanceCountsBySQL(narrowed): %v", err)
	}
	if want := map[storage.Stance]int{storage.StanceAgree: 2, "": 1}; !maps.Equal(narrowed, want) {
		t.Errorf("narrowed counts %v, want %v", narrowed, want)
	}
	inbox, err := f.objs.StanceCountsBySQL(f.ctx, "", nil, storage.ObjectFilter{Type: stanceRankType, Status: "inbox"})
	if err != nil {
		t.Fatalf("StanceCountsBySQL(inbox): %v", err)
	}
	if want := map[storage.Stance]int{storage.StanceLeanDisagree: 1}; !maps.Equal(inbox, want) {
		t.Errorf("inbox counts %v, want %v", inbox, want)
	}
}

// stanceSort checks Sort "stance": agree first, equal stances newest first, none last.
func stanceSort(t *testing.T, f *stanceFixture) {
	ids := func(t *testing.T, dir string) []string {
		t.Helper()
		list, _, err := f.objs.List(f.ctx, storage.ObjectFilter{Type: stanceRankType, Sort: "stance", Dir: dir})
		if err != nil {
			t.Fatalf("List(sort stance %s): %v", dir, err)
		}
		out := make([]string, len(list))
		for i, o := range list {
			out[i] = o.ID
		}
		return out
	}
	// Equal stances newest first; no stance last either way.
	if got, want := ids(t, ""), []string{"rank-agree-new", "rank-agree-old", "rank-neutral", "rank-disagree", "rank-none"}; !slices.Equal(got, want) {
		t.Errorf("asc order %v, want %v", got, want)
	}
	if got, want := ids(t, "desc"), []string{"rank-disagree", "rank-neutral", "rank-agree-new", "rank-agree-old", "rank-none"}; !slices.Equal(got, want) {
		t.Errorf("desc order %v, want %v", got, want)
	}
}

// stanceRestricted checks a restricted viewer neither counts nor sorts by stance.
func stanceRestricted(t *testing.T, f *stanceFixture) {
	viewer := storage.ScopedDriver(viewerOfType(stanceRankType, "prn_viewer"), f.drv).Objects()
	if got, err := viewer.StanceCounts(f.ctx, storage.ObjectFilter{Type: stanceRankType}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer StanceCounts = %v, %v; want ErrRestrictedViewer", got, err)
	}
	if got, err := viewer.StanceCountsBySQL(f.ctx, "1 = 1", nil, storage.ObjectFilter{Type: stanceRankType}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer StanceCountsBySQL = %v, %v; want ErrRestrictedViewer", got, err)
	}
	if got, _, err := viewer.List(f.ctx, storage.ObjectFilter{Type: stanceRankType, Sort: "stance"}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer List(sort stance) = %d rows, %v; want ErrRestrictedViewer", len(got), err)
	}
	if got, _, err := viewer.ListBySQL(f.ctx, "1 = 1", nil, storage.ObjectFilter{Sort: "stance"}); !errors.Is(err, storage.ErrRestrictedViewer) || len(got) != 0 {
		t.Errorf("viewer ListBySQL(sort stance) = %d rows, %v; want ErrRestrictedViewer", len(got), err)
	}
	if _, _, err := viewer.List(f.ctx, storage.ObjectFilter{Type: stanceRankType}); err != nil {
		t.Errorf("viewer List: %v", err)
	}
}

// stanceRankType is the type of the objects seedStanceRanks stores.
const stanceRankType = "stance-rank"

// seedStanceRanks stores active objects of stanceRankType with agree
// (twice, an hour apart), neutral, disagree and no stance, and an inbox
// one with lean-disagree.
func seedStanceRanks(t *testing.T, drv storage.StorageDriver, at time.Time) {
	t.Helper()
	agree, neutral, disagree, lean := storage.StanceAgree, storage.StanceNeutral, storage.StanceDisagree, storage.StanceLeanDisagree
	rows := []struct {
		id     string
		stance *storage.Stance
		status string
		age    time.Duration
	}{
		{"rank-agree-old", &agree, storage.ObjectStatusActive, 2 * time.Hour},
		{"rank-agree-new", &agree, storage.ObjectStatusActive, time.Hour},
		{"rank-neutral", &neutral, storage.ObjectStatusActive, 3 * time.Hour},
		{"rank-disagree", &disagree, storage.ObjectStatusActive, 4 * time.Hour},
		{"rank-none", nil, storage.ObjectStatusActive, 0},
		{"rank-inbox", &lean, "inbox", 5 * time.Hour},
	}
	for _, r := range rows {
		created := at.Add(-r.age)
		if err := drv.Objects().Create(context.Background(), &storage.KnowledgeObject{
			ID: r.id, Type: stanceRankType, RawContent: "rank " + r.id, Status: r.status,
			ContentHash: "sha256:" + r.id, Stance: r.stance, CreatedAt: created, UpdatedAt: created,
		}); err != nil {
			t.Fatalf("seed %s: %v", r.id, err)
		}
	}
}

// stanceSpreadType is the type of the objects seedStanceSpread stores.
const stanceSpreadType = "stance-spread"

// stanceSpreadEntity is the mention target of the entity slug names,
// as EntityStanceSpread builds it.
func stanceSpreadEntity(slug string) string {
	return storage.MentionTarget(uri.URI{Scheme: "ctxt", Namespace: "entity", ID: slug})
}

// seedStanceSpread stores objects mentioning the entities spread-a and
// spread-b across two profiles, once per driver: in profile prof-a of
// stanceSpreadType, spread-a is mentioned by agree (twice), neutral
// (also mentioning spread-b) and no stance; disagree mentions spread-b
// only. In prof-b, disagree and agree mention spread-a. An inbox
// lean-agree and a lean-disagree note in prof-a mention spread-a too.
func seedStanceSpread(t *testing.T, f *stanceFixture) {
	t.Helper()
	if _, err := f.objs.Get(f.ctx, "sp-a1"); err == nil {
		return
	}
	agree, neutral, disagree := storage.StanceAgree, storage.StanceNeutral, storage.StanceDisagree
	leanAgree, leanDisagree := storage.StanceLeanAgree, storage.StanceLeanDisagree
	a := uri.URI{Scheme: "ctxt", Namespace: "entity", ID: "spread-a"}
	b := uri.URI{Scheme: "ctxt", Namespace: "entity", ID: "spread-b"}
	rows := []struct {
		id, typ, status, profile string
		stance                   *storage.Stance
		mentions                 []uri.URI
	}{
		{"sp-a1", stanceSpreadType, storage.ObjectStatusActive, "prof-a", &agree, []uri.URI{a}},
		{"sp-a2", stanceSpreadType, storage.ObjectStatusActive, "prof-a", &agree, []uri.URI{a}},
		{"sp-a3", stanceSpreadType, storage.ObjectStatusActive, "prof-a", &neutral, []uri.URI{a, b}},
		{"sp-a4", stanceSpreadType, storage.ObjectStatusActive, "prof-a", nil, []uri.URI{a}},
		{"sp-a5", stanceSpreadType, storage.ObjectStatusActive, "prof-a", &disagree, []uri.URI{b}},
		{"sp-b1", stanceSpreadType, storage.ObjectStatusActive, "prof-b", &disagree, []uri.URI{a}},
		{"sp-b2", stanceSpreadType, storage.ObjectStatusActive, "prof-b", &agree, []uri.URI{a}},
		{"sp-inbox", stanceSpreadType, "inbox", "prof-a", &leanAgree, []uri.URI{a}},
		{"sp-note", "note", storage.ObjectStatusActive, "prof-a", &leanDisagree, []uri.URI{a}},
	}
	for _, r := range rows {
		o := &storage.KnowledgeObject{
			ID: r.id, Type: r.typ, RawContent: "spread " + r.id, Status: r.status, ProfileID: r.profile,
			ContentHash: "sha256:" + r.id, Stance: r.stance, CreatedAt: f.at, UpdatedAt: f.at,
		}
		if err := f.objs.Create(f.ctx, o); err != nil {
			t.Fatalf("seed %s: %v", r.id, err)
		}
		if _, err := f.drv.Edges().CreateMissing(f.ctx, storage.MentionEdges(o, r.mentions, true, f.at)); err != nil {
			t.Fatalf("seed %s mentions: %v", r.id, err)
		}
	}
}

// stanceDialect is the search dialect of drv.
func stanceDialect(drv storage.StorageDriver) search.Dialect {
	if sqlDialect(drv) == storage.SQLDialectPostgres {
		return search.DialectPostgres
	}
	return search.DialectSQLite
}

// stanceCountsBoundArgs checks StanceCountsBySQL over a compiled
// predicate with bound arguments and a filter with its own values: the
// filter's placeholders follow the predicate's, so each value binds
// where it was compiled. The predicate's entity and the filter's
// profile select different objects, so a placeholder bound to the other
// side's value changes the counts; they sum to ListBySQL's total for
// the same predicate, arguments and filter.
func stanceCountsBoundArgs(t *testing.T, f *stanceFixture) {
	seedStanceSpread(t, f)
	d := stanceDialect(f.drv)
	compile := func(t *testing.T, node search.Node) (string, []any) {
		t.Helper()
		where, args, err := search.CompileFor(d, node)
		if err != nil {
			t.Fatalf("compile %+v: %v", node, err)
		}
		return where, args
	}
	mentionA := search.ComparisonNode{Field: "mention", Operator: search.OpEq, Value: stanceSpreadEntity("spread-a")}
	mentionB := search.ComparisonNode{Field: "mention", Operator: search.OpEq, Value: stanceSpreadEntity("spread-b")}
	for _, tc := range []struct {
		name    string
		node    search.Node
		profile string
		want    map[storage.Stance]int
	}{
		{"mention a in prof-a", mentionA, "prof-a",
			map[storage.Stance]int{storage.StanceAgree: 2, storage.StanceNeutral: 1, "": 1}},
		{"mention a in prof-b", mentionA, "prof-b",
			map[storage.Stance]int{storage.StanceAgree: 1, storage.StanceDisagree: 1}},
		{"mention b in prof-a", mentionB, "prof-a",
			map[storage.Stance]int{storage.StanceNeutral: 1, storage.StanceDisagree: 1}},
		{"mention a and stance in agree, neutral in prof-a",
			search.AndNode{Children: []search.Node{mentionA,
				search.ComparisonNode{Field: "stance", Operator: search.OpIn, Value: []string{"agree", "neutral"}}}},
			"prof-a", map[storage.Stance]int{storage.StanceAgree: 2, storage.StanceNeutral: 1}},
		{"mention a and stance disagree in prof-b",
			search.AndNode{Children: []search.Node{mentionA,
				search.ComparisonNode{Field: "stance", Operator: search.OpEq, Value: "disagree"}}},
			"prof-b", map[storage.Stance]int{storage.StanceDisagree: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			where, args := compile(t, tc.node)
			if len(args) == 0 {
				t.Fatalf("compiled %q binds no arguments", where)
			}
			filter := storage.ObjectFilter{Type: stanceSpreadType, ProfileID: tc.profile}
			got, err := f.objs.StanceCountsBySQL(f.ctx, where, args, filter)
			if err != nil {
				t.Fatalf("StanceCountsBySQL(%q, %v): %v", where, args, err)
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("counts %v, want %v", got, tc.want)
			}
			_, total, err := f.objs.ListBySQL(f.ctx, where, args, filter)
			if err != nil {
				t.Fatalf("ListBySQL(%q, %v): %v", where, args, err)
			}
			sum := 0
			for _, n := range got {
				sum += n
			}
			if sum != total {
				t.Errorf("counts sum to %d, ListBySQL total %d", sum, total)
			}
		})
	}
}

// stanceSpreadSearchParity checks the search engine's stance counts
// over the predicate EntityStanceSpread builds (mention==<entity>, as
// the owner, profile filter only) against the owner's searches: each
// stance's count is the total of mention==<entity>;stance=in=(<stance>)
// with the same profile, and the counts sum to mention==<entity>'s.
func stanceSpreadSearchParity(t *testing.T, f *stanceFixture) {
	seedStanceSpread(t, f)
	engine := search.NewEngineWithDialect(stanceDialect(f.drv))
	mention := search.ComparisonNode{Field: "mention", Operator: search.OpEq, Value: stanceSpreadEntity("spread-a")}
	for _, tc := range []struct {
		profile string
		want    map[storage.Stance]int
	}{
		{"prof-a", map[storage.Stance]int{storage.StanceAgree: 2, storage.StanceNeutral: 1, storage.StanceLeanDisagree: 1, "": 1}},
		{"prof-b", map[storage.Stance]int{storage.StanceAgree: 1, storage.StanceDisagree: 1}},
		{"", map[storage.Stance]int{storage.StanceAgree: 3, storage.StanceNeutral: 1, storage.StanceLeanDisagree: 1, storage.StanceDisagree: 1, "": 1}},
	} {
		t.Run("profile "+tc.profile, func(t *testing.T) {
			filter := storage.ObjectFilter{ProfileID: tc.profile}
			got, err := engine.StanceCountsAs(f.ctx, nil, f.objs, mention, filter)
			if err != nil {
				t.Fatalf("StanceCountsAs: %v", err)
			}
			if !maps.Equal(got, tc.want) {
				t.Errorf("counts %v, want %v", got, tc.want)
			}
			total := func(t *testing.T, node search.Node) int {
				t.Helper()
				_, n, err := engine.SearchNodeAs(f.ctx, nil, f.objs, node, storage.ObjectFilter{ProfileID: tc.profile, Limit: 1})
				if err != nil {
					t.Fatalf("SearchNodeAs(%+v): %v", node, err)
				}
				return n
			}
			sum := 0
			for _, st := range storage.Stances {
				sum += got[st]
				node := search.AndNode{Children: []search.Node{mention,
					search.ComparisonNode{Field: "stance", Operator: search.OpIn, Value: []string{string(st)}}}}
				if n := total(t, node); n != got[st] {
					t.Errorf("stance %s: count %d, search total %d", st, got[st], n)
				}
			}
			if all := total(t, mention); all != sum+got[""] {
				t.Errorf("counts sum to %d, mention search total %d", sum+got[""], all)
			}
		})
	}
}
