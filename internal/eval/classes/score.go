package classes

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Leg is one retrieval path of the product.
type Leg string

// The legs, in report order. FTS and Vector are the two legs the hybrid
// search fuses; Hybrid is what a default find returns.
const (
	FTS    Leg = "fts"
	Vector Leg = "vector"
	Hybrid Leg = "hybrid"
)

// Legs lists the legs in report order.
var Legs = []Leg{FTS, Vector, Hybrid}

// K is the cut-off of recall@K; Depth is how many ranked ids a leg is
// asked for, so a decoy below rank K is still seen.
const (
	K     = 5
	Depth = 10
)

// Hit is one ranked object. Scored is set when the leg reports how it
// ordered it (the hybrid leg does): the fused score, then the full-text and
// vector contributions that break an equal score. Hits equal on all three
// are a tie the ranking breaks by object id, which says nothing about
// relevance.
type Hit struct {
	ID          string
	Score       float64
	FTS, Vector float64
	Scored      bool
}

// rankKey is what the ranking orders a scored hit by, before the object id.
func (h Hit) rankKey() [3]float64 { return [3]float64{h.Score, h.FTS, h.Vector} }

// Retriever ranks objects for a query on one leg, best first, at most
// limit of them. An error means the leg could not run; a leg that finds
// nothing returns no hits and no error.
type Retriever interface {
	Search(ctx context.Context, leg Leg, query string, limit int) ([]Hit, error)
}

// Outcome is one query on one leg.
type Outcome struct {
	Query  Query
	Leg    Leg
	Ranked []string
	// Recall is the share of expected objects in the first K.
	Recall float64
	// RR is 1/rank of the first expected object in Ranked, 0 when absent.
	// Objects with exactly the expected object's rank key share their
	// ranks: the rank is the midpoint of the tie group.
	RR float64
	// FalseMatches counts must-not-outrank objects that order strictly
	// before the best expected object (ranked above it when the leg
	// reports no scores), or sit in the first K when none was found.
	FalseMatches int
	// Ties counts must-not-outrank objects whose rank key equals the
	// best expected object's. Neither credited nor blamed: the order of
	// such objects is decided by id.
	Ties int
}

// Score computes the metrics of one ranked list.
func Score(q Query, leg Leg, hits []Hit) Outcome {
	o := Outcome{Query: q, Leg: leg}
	for _, h := range hits {
		o.Ranked = append(o.Ranked, h.ID)
	}
	want := set(q.Expected)
	first := -1
	found := 0
	for i, h := range hits {
		if want[h.ID] {
			if first < 0 {
				first = i
			}
			if i < K {
				found++
			}
		}
	}
	o.Recall = float64(found) / float64(len(q.Expected))
	decoy := set(q.MustNotOutrank)
	if first < 0 {
		for i, h := range hits {
			if decoy[h.ID] && i < K {
				o.FalseMatches++
			}
		}
		return o
	}
	best := hits[first]
	better, tied := first, 0 // objects ranked above the best expected one
	if best.Scored {
		better, tied = 0, 0
		for i, h := range hits {
			switch {
			case i == first:
			case above(h, best):
				better++
			case h.rankKey() == best.rankKey():
				tied++
			}
		}
	}
	o.RR = 1 / (float64(better) + 1 + float64(tied)/2)
	o.countDecoys(hits, first, decoy)
	return o
}

// countDecoys counts the decoys that order before hits[first], the best
// expected object, and those tied with it.
func (o *Outcome) countDecoys(hits []Hit, first int, decoy map[string]bool) {
	best := hits[first]
	for i, h := range hits {
		if !decoy[h.ID] {
			continue
		}
		switch {
		case best.Scored && h.rankKey() == best.rankKey():
			o.Ties++
		case best.Scored && above(h, best), !best.Scored && i < first:
			o.FalseMatches++
		}
	}
}

// above reports whether the ranking orders a before b on relevance.
func above(a, b Hit) bool {
	ka, kb := a.rankKey(), b.rankKey()
	return slices.Compare(ka[:], kb[:]) > 0
}

func set(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// Run asks r every query on every leg. A leg that errors fails the run:
// a silent fallback would score one leg as another.
func Run(ctx context.Context, r Retriever, qs []Query) ([]Outcome, error) {
	var out []Outcome
	for _, q := range qs {
		for _, leg := range Legs {
			hits, err := r.Search(ctx, leg, q.Text, Depth)
			if err != nil {
				return nil, fmt.Errorf("query %s, leg %s: %w", q.ID, leg, err)
			}
			out = append(out, Score(q, leg, hits))
		}
	}
	return out, nil
}

// Cell aggregates one class on one leg.
type Cell struct {
	Queries      int
	Recall       float64 // mean recall@K
	MRR          float64
	FalseMatches int
	Ties         int
	// HasDecoys is whether any query of the cell names must-not-outrank
	// objects, so FalseMatches is meaningful.
	HasDecoys bool
	// Empty counts queries the leg answered with no results at all.
	Empty int
}

// Card is the per-class, per-leg scorecard.
type Card map[Class]map[Leg]Cell

// Summarize aggregates outcomes into a Card.
func Summarize(outs []Outcome) Card {
	card := Card{}
	for _, o := range outs {
		if card[o.Query.Class] == nil {
			card[o.Query.Class] = map[Leg]Cell{}
		}
		c := card[o.Query.Class][o.Leg]
		c.Queries++
		c.Recall += o.Recall
		c.MRR += o.RR
		c.FalseMatches += o.FalseMatches
		c.Ties += o.Ties
		c.HasDecoys = c.HasDecoys || len(o.Query.MustNotOutrank) > 0
		if len(o.Ranked) == 0 {
			c.Empty++
		}
		card[o.Query.Class][o.Leg] = c
	}
	for _, legs := range card {
		for leg, c := range legs {
			c.Recall /= float64(c.Queries)
			c.MRR /= float64(c.Queries)
			legs[leg] = c
		}
	}
	return card
}

// Write prints the scorecard: one row per class and leg.
func (c Card) Write(w io.Writer) {
	fmt.Fprintf(w, "%-15s %-7s %7s %9s %6s %12s %5s %6s\n", "class", "leg", "queries", "recall@"+fmt.Sprint(K), "MRR", "false-match", "ties", "empty")
	for _, cl := range Classes {
		for _, leg := range Legs {
			cell, ok := c[cl][leg]
			if !ok {
				continue
			}
			fm, ties := "-", "-"
			if cell.HasDecoys {
				fm, ties = fmt.Sprint(cell.FalseMatches), fmt.Sprint(cell.Ties)
			}
			fmt.Fprintf(w, "%-15s %-7s %7d %9.2f %6.2f %12s %5s %6d\n", cl, leg, cell.Queries, cell.Recall, cell.MRR, fm, ties, cell.Empty)
		}
	}
}

// WriteDetail prints every query's ranked ids per leg, for a failing row.
func WriteDetail(w io.Writer, outs []Outcome) {
	sorted := outs
	for _, o := range sorted {
		fmt.Fprintf(w, "%-26s %-7s recall=%.2f rr=%.2f fm=%d ties=%d  expected=%s  got=%s\n",
			o.Query.ID, o.Leg, o.Recall, o.RR, o.FalseMatches, o.Ties,
			strings.Join(o.Query.Expected, ","), strings.Join(head(o.Ranked, K), ","))
	}
}

func head(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// ControlFailures lists the control queries a leg did not answer with the
// expected object first. The controls are verbatim sentences, so every
// leg must pass them; a retriever returning nothing fails all of them.
func ControlFailures(outs []Outcome) []string {
	var bad []string
	for _, o := range outs {
		if o.Query.Class != Control {
			continue
		}
		if len(o.Ranked) == 0 || o.RR != 1 {
			bad = append(bad, fmt.Sprintf("%s on %s leg: want %s first, got %v", o.Query.ID, o.Leg, strings.Join(o.Query.Expected, ","), head(o.Ranked, K)))
		}
	}
	return bad
}
