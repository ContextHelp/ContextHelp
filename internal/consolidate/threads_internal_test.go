package consolidate

import (
	"fmt"
	"math/rand"
	"sort"
	"testing"
)

// A conflict thread is never split: whatever the bounds, every statement
// of a thread lands on the same page, and the pages together carry every
// statement exactly once.
func TestPaginate_ThreadsNeverSplit(t *testing.T) {
	for seed := int64(0); seed < 300; seed++ {
		rng := rand.New(rand.NewSource(seed))
		n := 3 + rng.Intn(40)
		var stmts []*stmt
		memberOf := map[string]*stmt{}
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("c%02d", i)
			s := &stmt{members: []member{{id: id}}, objects: map[string]bool{}}
			s.ID = statementID([]string{id})
			s.Score = rng.Float64()
			s.Evidence = []Evidence{{ObjectID: fmt.Sprintf("o%d", rng.Intn(5))}}
			stmts = append(stmts, s)
			memberOf[id] = s
		}
		var links []link
		for k := rng.Intn(n); k > 0; k-- {
			a, b := rng.Intn(n), rng.Intn(n)
			typ := LinkContradicts
			if rng.Intn(2) == 0 {
				typ = LinkSupersedes
			}
			links = append(links, link{a: fmt.Sprintf("c%02d", a), b: fmt.Sprintf("c%02d", b), typ: typ})
		}
		units, threads := buildUnits(stmts, links, memberOf)
		sort.SliceStable(units, func(i, j int) bool { return units[i].score > units[j].score })
		lim := Limits{Statements: 1 + rng.Intn(8), PerObject: 1 + rng.Intn(4)}.WithDefaults()

		seen := map[string]int{}
		for page := 0; page < 100; page++ {
			taken, next, _, _ := paginate(units, lim, page)
			pageOf := map[string]int{}
			for _, u := range taken {
				for _, s := range u.stmts {
					seen[s.ID]++
					pageOf[s.ID] = page
				}
			}
			for _, th := range threads {
				var pages []int
				for _, id := range th.Statements {
					if p, ok := pageOf[id]; ok {
						pages = append(pages, p)
					}
				}
				if len(pages) != 0 && len(pages) != len(th.Statements) {
					t.Fatalf("seed %d page %d: thread %s split: %d of %d statements", seed, page, th.ID, len(pages), len(th.Statements))
				}
			}
			if next == "" {
				break
			}
		}
		for _, s := range stmts {
			if seen[s.ID] != 1 {
				t.Fatalf("seed %d: statement %s on %d pages", seed, s.ID, seen[s.ID])
			}
		}
	}
}
