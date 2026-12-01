package entitymerge

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// state is what a pass loaded: the canonical entities with their labels.
type state struct {
	info  map[string]*entityInfo
	order []string
	// decided are the pairs already merged or ruled out.
	decided map[string]bool
}

func load(ctx context.Context, es storage.EntityStore, ns string) (*state, error) {
	ents, err := es.List(ctx, storage.EntityFilter{Namespace: ns, CanonicalOnly: true})
	if err != nil {
		return nil, fmt.Errorf("entity merge: %w", err)
	}
	labels, err := es.ListLabels(ctx, storage.LabelFilter{Namespace: ns})
	if err != nil {
		return nil, fmt.Errorf("entity merge: %w", err)
	}
	st := &state{info: map[string]*entityInfo{}, decided: map[string]bool{}}
	for _, e := range ents {
		st.info[e.Slug] = &entityInfo{e: e}
		st.order = append(st.order, e.Slug)
	}
	slices.Sort(st.order)
	for _, l := range labels {
		in := st.info[l.Canonical]
		if in == nil || l.Kind == storage.LabelKindFormer || in.e.Namespace != l.Namespace {
			continue
		}
		in.labels = append(in.labels, l)
	}
	for _, in := range st.info {
		slices.SortFunc(in.labels, func(x, y storage.EntityLabel) int {
			return cmp.Or(cmp.Compare(rankKind(x.Kind), rankKind(y.Kind)), cmp.Compare(x.Norm, y.Norm), cmp.Compare(x.Lang, y.Lang))
		})
	}
	decided, err := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Namespace: ns})
	if err != nil {
		return nil, fmt.Errorf("entity merge: %w", err)
	}
	for _, c := range decided {
		if c.Status != storage.CandidatePending {
			st.decided[c.ID] = true
		}
	}
	return st, nil
}

// rankKind orders the label kinds pref, alt.
func rankKind(k string) int {
	if k == storage.LabelKindPref {
		return 0
	}
	return 1
}

// distinctNorms returns the labels of in, one per match key, at most
// maxLabelsPerEntity, the preferred first.
func (in *entityInfo) distinctLabels() []storage.EntityLabel {
	var out []storage.EntityLabel
	seen := map[string]bool{}
	for _, l := range in.labels {
		if seen[l.Norm] {
			continue
		}
		seen[l.Norm] = true
		out = append(out, l)
		if len(out) == maxLabelsPerEntity {
			break
		}
	}
	return out
}

// describe is the text a label is embedded as: the label, the
// namespace, and the first sentence of an object that carries the
// entity, so "Mercure" the god, the planet and the element embed apart.
func describe(label, ns string, ctxs []Context, norm string) string {
	text := label + " (" + ns + ")"
	var first string
	for _, c := range ctxs {
		if c.Norm == norm && c.Sentence != "" {
			first = c.Sentence
			break
		}
	}
	if first == "" && len(ctxs) > 0 {
		first = ctxs[0].Sentence
	}
	if first = strings.TrimSpace(first); first != "" {
		text += ": " + first
	}
	return text
}

// embed fills the vectors of every entity: from the cache, else from the
// embedder; a dry run only counts what is missing. Without an embedder no
// vector exists and the vector stage finds nothing.
func (st *state) embed(ctx context.Context, d Deps, dry bool, rep *Report) error {
	if d.Embedder == nil {
		rep.Notes = append(rep.Notes, "no embedding model: only name matches are found")
		return nil
	}
	model, err := d.Embedder.Model(ctx)
	if err != nil {
		rep.Notes = append(rep.Notes, fmt.Sprintf("no embedding model (%v): only name matches are found", err))
		return nil
	}
	type item struct {
		in   *entityInfo
		text string
		key  string
	}
	var items []item
	for _, slug := range st.order {
		in := st.info[slug]
		if len(in.labels) == 0 {
			continue
		}
		prof, err := st.profile(ctx, d, in)
		if err != nil {
			return err
		}
		for _, l := range in.distinctLabels() {
			text := describe(l.Label, in.e.Namespace, prof.Contexts, l.Norm)
			items = append(items, item{in, text, storage.VectorKey(text)})
		}
	}
	keys := make([]string, 0, len(items))
	for _, it := range items {
		keys = append(keys, it.key)
	}
	cached, err := d.Store.LabelVectors(ctx, model, keys)
	if err != nil {
		return fmt.Errorf("entity merge: %w", err)
	}
	var fresh []storage.LabelVector
	failed := false
	for _, it := range items {
		v, ok := cached[it.key]
		var vec []float32
		switch {
		case ok:
			vec = v.Vector
		case dry:
			rep.Embeddings++
		case failed:
		default:
			emb, err := d.Embedder.Embed(ctx, it.text)
			if err != nil || len(emb) == 0 {
				rep.Notes = append(rep.Notes, fmt.Sprintf("embedding model unavailable (%v): vector candidates skipped", errOr(err, "empty vector")))
				failed = true
				continue
			}
			fresh = append(fresh, storage.LabelVector{Key: it.key, Model: model, Vector: emb})
			cached[it.key] = fresh[len(fresh)-1]
			vec = emb
			rep.Embeddings++
		}
		if n := unit(vec); n != nil {
			it.in.vecs = append(it.in.vecs, n)
		}
	}
	if len(fresh) > 0 {
		if err := d.Store.PutLabelVectors(ctx, fresh); err != nil {
			return fmt.Errorf("entity merge: %w", err)
		}
	}
	return nil
}

func errOr(err error, s string) string {
	if err != nil {
		return err.Error()
	}
	return s
}

// unit scales v to length 1; nil for a zero or empty vector.
func unit(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 {
		return nil
	}
	n := float32(1 / math.Sqrt(sum))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * n
	}
	return out
}

func dot(a, b []float32) float64 {
	if len(a) != len(b) {
		return 0
	}
	var s float64
	for i := range a {
		s += float64(a[i]) * float64(b[i])
	}
	return s
}

// profile returns the Profile of in, read once.
func (st *state) profile(ctx context.Context, d Deps, in *entityInfo) (*Profile, error) {
	if in.prof != nil {
		return in.prof, nil
	}
	in.prof = &Profile{}
	if d.Evidence != nil {
		p, err := d.Evidence.Profile(ctx, in.e, in.labels)
		if err != nil {
			return nil, fmt.Errorf("entity merge: evidence of %s: %w", in.e.Slug, err)
		}
		*in.prof = p
	}
	return in.prof, nil
}

// generate finds the candidate pairs: within each namespace, every two
// canonical entities whose names look alike.
func (st *state) generate(cfg Config) []*cand {
	var out []*cand
	for i, sa := range st.order {
		a := st.info[sa]
		for _, sb := range st.order[i+1:] {
			b := st.info[sb]
			if a.e.Namespace != b.e.Namespace || split(a.e, b.e) || st.decided[storage.PairID(sa, sb)] {
				continue
			}
			method, sim := lexical(a, b, cfg)
			cos := cosine(a, b)
			if method == "" && cos < cfg.ReviewThreshold {
				continue
			}
			if method == "" {
				method = "vector"
			}
			c := &cand{a: a.e, b: b.e}
			winner, loser := a, b
			if !olderThan(a.e, b.e) {
				winner, loser = b, a
			}
			c.Namespace = a.e.Namespace
			c.Winner, c.Loser = winner.e.Slug, loser.e.Slug
			c.WinnerLabel, c.LoserLabel = display(winner), display(loser)
			c.Method, c.Cosine, c.Similarity = method, round(cos), round(sim)
			c.score = math.Max(cos, sim)
			if method == "key" || method == "skeleton" {
				c.score = math.Max(c.score, 1)
			}
			out = append(out, c)
		}
	}
	return out
}

func round(f float64) float64 { return math.Round(f*1000) / 1000 }

func olderThan(a, b *storage.Entity) bool {
	return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.Slug, b.Slug)) <= 0
}

// display is the label an entity is shown by.
func display(in *entityInfo) string {
	if in.e.Title != "" {
		return in.e.Title
	}
	if len(in.labels) > 0 {
		return in.labels[0].Label
	}
	return in.e.Slug
}

// lexical compares the names of two entities: a shared match key (a
// pair the homonym guard held back), the same consonant skeleton, or a
// Jaro-Winkler score at the threshold. It returns the strongest method
// and the best Jaro-Winkler score.
func lexical(a, b *entityInfo, cfg Config) (method string, best float64) {
	rank := 0
	for _, la := range a.labels {
		for _, lb := range b.labels {
			var r int
			switch {
			case la.Norm == lb.Norm:
				r, best = 3, 1
			case entitylabel.SameSkeleton(la.Norm, lb.Norm):
				r = 2
				best = math.Max(best, entitylabel.JaroWinkler(la.Norm, lb.Norm))
			default:
				jw := entitylabel.JaroWinkler(la.Norm, lb.Norm)
				best = math.Max(best, jw)
				if jw >= cfg.JaroWinkler {
					r = 1
				}
			}
			rank = max(rank, r)
		}
	}
	return [...]string{"", "similar", "skeleton", "key"}[rank], best
}

// cosine is the best cosine between a vector of a and one of b.
func cosine(a, b *entityInfo) float64 {
	best := 0.0
	for _, va := range a.vecs {
		for _, vb := range b.vecs {
			best = math.Max(best, dot(va, vb))
		}
	}
	return best
}
