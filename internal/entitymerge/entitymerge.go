// Package entitymerge is the deterministic cross-language merge of
// entities (ADR-087 section 2, stage 0): two canonical entities of one
// namespace that carry a label with the same match key are the same
// entity, and the younger redirects to the older. The namespace is a hard
// gate. Embedding candidates, corroboration and model adjudication (the
// later stages) build on Candidate and Outcome: a stage proposes a
// Candidate with its own Method and the same Apply decides.
package entitymerge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Candidate is a proposal to merge Loser into Winner: both are canonical
// entities of one namespace and carry a label with the match key Norm.
type Candidate struct {
	Namespace string `json:"namespace"`
	Loser     string `json:"loser"`
	Winner    string `json:"winner"`
	// Method is exact when the two labels are equal as written, fold when
	// only their folded keys are.
	Method storage.MergeMethod `json:"method"`
	Norm   string              `json:"norm"`
	// LoserLabel and WinnerLabel are the two labels that share Norm.
	LoserLabel  string `json:"loser_label"`
	WinnerLabel string `json:"winner_label"`
}

// Outcome is what Apply did with one Candidate: it merged it, skipped it
// (already merged, an entity gone) or the store refused it.
type Outcome struct {
	Candidate
	Merged  bool   `json:"merged"`
	Skipped string `json:"skipped,omitempty"`
	Refused string `json:"refused,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Result is what a merge or an unmerge did, or with DryRun would do.
type Result struct {
	// Loser is the entity that redirects, Winner the one it redirects to.
	Loser  string `json:"loser"`
	Winner string `json:"winner"`
	// Method is how the merge was decided; empty for an unmerge.
	Method storage.MergeMethod `json:"method,omitempty"`
	DryRun bool                `json:"dry_run,omitempty"`
	Merged bool                `json:"merged,omitempty"`
	// Unmerged is true when an unmerge cleared the redirect.
	Unmerged bool `json:"unmerged,omitempty"`
}

// Candidates lists the merges the exact and folded label keys call for in
// namespace (every namespace when it is empty), in a stable order. Within
// a namespace, entities linked by a shared key form one cluster, the
// oldest (then the smallest slug) is its winner and each other member
// proposes a merge into it. A pair an operator split (distinct_from) and
// a former name never drive a merge.
func Candidates(ctx context.Context, es storage.EntityStore, namespace string) ([]Candidate, error) {
	labels, err := es.ListLabels(ctx, storage.LabelFilter{Namespace: namespace})
	if err != nil {
		return nil, fmt.Errorf("entity candidates: %w", err)
	}
	ents, err := es.List(ctx, storage.EntityFilter{Namespace: namespace, CanonicalOnly: true})
	if err != nil {
		return nil, fmt.Errorf("entity candidates: %w", err)
	}
	info := make(map[string]*storage.Entity, len(ents))
	for _, e := range ents {
		info[e.Slug] = e
	}
	return candidatesOf(labels, info), nil
}

// candidatesOf is Candidates over labels already read; info holds the
// canonical entities.
func candidatesOf(labels []storage.EntityLabel, info map[string]*storage.Entity) []Candidate {
	type key struct{ ns, norm string }
	byKey := map[key][]storage.EntityLabel{}
	var usable []storage.EntityLabel
	for _, l := range labels {
		e := info[l.Canonical]
		// The namespace gate: a label counts only inside its entity's
		// namespace, and keys are grouped per namespace.
		if l.Kind == storage.LabelKindFormer || e == nil || e.Namespace != l.Namespace {
			continue
		}
		byKey[key{l.Namespace, l.Norm}] = append(byKey[key{l.Namespace, l.Norm}], l)
		usable = append(usable, l)
	}
	own := map[string][]storage.EntityLabel{}
	for _, l := range labels {
		own[l.Canonical] = append(own[l.Canonical], l)
	}
	uf := newUnionFind()
	for k, ls := range byKey {
		for _, l := range ls[1:] {
			a, b := info[ls[0].Canonical], info[l.Canonical]
			if l.Canonical != ls[0].Canonical && !split(a, b) && Homonym(a, b, own[a.Slug], own[b.Slug], k.norm) == "" {
				uf.union(k.ns+"\x00"+ls[0].Canonical, k.ns+"\x00"+l.Canonical)
			}
		}
	}
	clusters := map[string][]string{}
	for slug, e := range info {
		root := uf.find(e.Namespace + "\x00" + slug)
		clusters[root] = append(clusters[root], slug)
	}
	var out []Candidate
	for _, members := range clusters {
		if len(members) < 2 {
			continue
		}
		winner := oldest(members, info)
		for _, loser := range members {
			if loser == winner || split(info[loser], info[winner]) {
				continue
			}
			if c, ok := evidence(loser, winner, members, usable, info[loser].Namespace); ok {
				out = append(out, c)
			}
		}
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Winner, b.Winner), cmp.Compare(a.Loser, b.Loser))
	})
	return out
}

// split reports whether an operator split a from b.
func split(a, b *storage.Entity) bool {
	return slices.Contains(storage.DistinctFrom(a), b.Slug) || slices.Contains(storage.DistinctFrom(b), a.Slug)
}

// oldest is the member created first, the smallest slug on a tie.
func oldest(members []string, info map[string]*storage.Entity) string {
	return slices.MinFunc(members, func(a, b string) int {
		return cmp.Or(info[a].CreatedAt.Compare(info[b].CreatedAt), cmp.Compare(a, b))
	})
}

func labelOrder(a, b storage.EntityLabel) int {
	return cmp.Or(cmp.Compare(a.Label, b.Label), cmp.Compare(a.Lang, b.Lang), cmp.Compare(a.ID, b.ID))
}

// evidence picks the shared key that justifies merging loser into winner:
// a key the loser shares with the winner, else one it shares with another
// member of the cluster (the chain that joined them); the smallest key
// among those, so the answer is stable.
func evidence(loser, winner string, members []string, labels []storage.EntityLabel, ns string) (Candidate, bool) {
	byNorm := map[string][]storage.EntityLabel{}
	for _, l := range labels {
		if l.Namespace == ns && slices.Contains(members, l.Canonical) {
			byNorm[l.Norm] = append(byNorm[l.Norm], l)
		}
	}
	var best Candidate
	var found, bestWithWinner bool
	for norm, ls := range byNorm {
		var mine, others []storage.EntityLabel
		withWinner := false
		for _, l := range ls {
			if l.Canonical == loser {
				mine = append(mine, l)
				continue
			}
			others = append(others, l)
			withWinner = withWinner || l.Canonical == winner
		}
		if len(mine) == 0 || len(others) == 0 {
			continue
		}
		if found && (bestWithWinner && !withWinner || bestWithWinner == withWinner && best.Norm < norm) {
			continue
		}
		slices.SortFunc(mine, labelOrder)
		slices.SortFunc(others, func(a, b storage.EntityLabel) int {
			return cmp.Or(cmp.Compare(boolRank(a.Canonical == winner), boolRank(b.Canonical == winner)), labelOrder(a, b))
		})
		best = Candidate{
			Namespace: ns, Loser: loser, Winner: winner, Norm: norm,
			LoserLabel: mine[0].Label, WinnerLabel: others[0].Label, Method: storage.MergeFold,
		}
		if entitylabel.Fold(best.LoserLabel) == entitylabel.Fold(best.WinnerLabel) {
			best.Method = storage.MergeExact
		}
		found, bestWithWinner = true, withWinner
	}
	return best, found
}

// boolRank orders true before false.
func boolRank(b bool) int {
	if b {
		return 0
	}
	return 1
}

// unionFind is a disjoint-set forest over string keys.
type unionFind struct{ parent map[string]string }

func newUnionFind() *unionFind { return &unionFind{parent: map[string]string{}} }

func (u *unionFind) find(x string) string {
	for {
		p, ok := u.parent[x]
		if !ok || p == x {
			return x
		}
		u.parent[x] = u.parent[p]
		x = p
	}
}

func (u *unionFind) union(a, b string) {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return
	}
	// The smaller key is the root: deterministic whatever the map order.
	if rb < ra {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
	if _, ok := u.parent[ra]; !ok {
		u.parent[ra] = ra
	}
}

// Apply merges each candidate and reports what happened to it. A pair the
// store refuses (the namespace gate among the reasons) is reported and
// left; one already merged by an earlier candidate of the plan is skipped.
func Apply(ctx context.Context, es storage.EntityStore, cands []Candidate) []Outcome {
	out := make([]Outcome, 0, len(cands))
	for _, c := range cands {
		o := Outcome{Candidate: c}
		err := es.Merge(ctx, c.Loser, c.Winner, c.Method)
		switch {
		case err == nil:
			o.Merged = true
		case errors.Is(err, storage.ErrMergeLoser):
			o.Skipped = "already merged"
		case errors.Is(err, storage.ErrNotFound):
			o.Skipped = "entity not found"
		case errors.Is(err, storage.ErrMergeRefused):
			o.Refused = err.Error()
		default:
			o.Error = err.Error()
		}
		out = append(out, o)
	}
	return out
}

// Attached is what AttachMentionLabels did.
type Attached struct {
	// Labels is how many labels it stored that were new.
	Labels int `json:"labels"`
	// Merged is how many entities it merged because of them.
	Merged int `json:"merged"`
}

// AttachMentionLabels records the surface forms the entity_mention nodes
// of obj carry as labels of the entities they name, then merges the
// entities those labels bring together (the deterministic stage). It
// stores and merges nothing for a label already recorded, so a repeat
// run, and a re-derivation, leave an operator's split alone. A mention
// whose entity has no row is left out.
func AttachMentionLabels(ctx context.Context, es storage.EntityStore, obj *storage.KnowledgeObject, now time.Time) (Attached, error) {
	var res Attached
	var labels []storage.EntityLabel
	ents := map[string]*storage.Entity{}
	for _, l := range storage.MentionLabels(obj, now) {
		e, ok := ents[l.EntitySlug]
		if !ok {
			var err error
			if e, err = es.Get(ctx, l.EntitySlug); err != nil && !errors.Is(err, storage.ErrNotFound) {
				return res, fmt.Errorf("attach labels of %s: %w", obj.ID, err)
			}
			ents[l.EntitySlug] = e
		}
		if e != nil {
			labels = append(labels, l)
		}
	}
	if len(labels) == 0 {
		return res, nil
	}
	n, err := es.AddLabels(ctx, labels)
	if err != nil {
		return res, fmt.Errorf("attach labels of %s: %w", obj.ID, err)
	}
	res.Labels = n
	if n == 0 {
		return res, nil
	}
	cands, err := forLabels(ctx, es, labels, ents)
	if err != nil {
		return res, err
	}
	for _, o := range Apply(ctx, es, cands) {
		if o.Merged {
			res.Merged++
		}
	}
	return res, nil
}

// forLabels proposes the merges the labels bring about: for each key, the
// canonical entities of the label's namespace that carry it.
func forLabels(ctx context.Context, es storage.EntityStore, labels []storage.EntityLabel, owners map[string]*storage.Entity) ([]Candidate, error) {
	type key struct{ ns, norm string }
	seen := map[key]bool{}
	var found []storage.EntityLabel
	info := map[string]*storage.Entity{}
	for _, l := range labels {
		k := key{owners[l.EntitySlug].Namespace, l.Norm}
		if seen[k] || l.Kind == storage.LabelKindFormer {
			continue
		}
		seen[k] = true
		ls, err := es.ListLabels(ctx, storage.LabelFilter{Namespace: k.ns, Norm: k.norm})
		if err != nil {
			return nil, fmt.Errorf("attach labels: %w", err)
		}
		for _, x := range ls {
			if info[x.Canonical] == nil {
				e, err := es.Get(ctx, x.Canonical)
				if err != nil {
					continue
				}
				info[x.Canonical] = e
			}
		}
		found = append(found, ls...)
	}
	// The homonym guard reads every label of the entities involved, not
	// only those that share a key.
	have := map[string]bool{}
	for _, l := range found {
		have[l.ID] = true
	}
	for slug := range info {
		all, err := es.Labels(ctx, slug)
		if err != nil {
			continue
		}
		for _, l := range all {
			if !have[l.ID] {
				have[l.ID] = true
				l.Namespace = info[slug].Namespace
				found = append(found, l)
			}
		}
	}
	return candidatesOf(found, info), nil
}
