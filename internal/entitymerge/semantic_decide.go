package entitymerge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// corroborate fills the signals and the language flag of each pair.
func (st *state) corroborate(ctx context.Context, d Deps, cands []*cand) error {
	for _, c := range cands {
		a, b := st.info[c.a.Slug], st.info[c.b.Slug]
		pa, err := st.profile(ctx, d, a)
		if err != nil {
			return err
		}
		pb, err := st.profile(ctx, d, b)
		if err != nil {
			return err
		}
		c.Signals = signals(a, b, pa, pb)
		c.CrossLanguage = !sharesLanguage(pa.Langs, pb.Langs)
	}
	return nil
}

// signals counts the independent corroboration signals of a pair.
func signals(a, b *entityInfo, pa, pb *Profile) []string {
	var out []string
	own := []string{a.e.Slug, b.e.Slug}
	if slices.ContainsFunc(pa.CoMentioned, func(s string) bool { return !slices.Contains(own, s) && slices.Contains(pb.CoMentioned, s) }) {
		out = append(out, string(SignalCoMentioned))
	}
	sa, sb := sameAs(a.e), sameAs(b.e)
	if slices.ContainsFunc(sa, func(s string) bool { return slices.Contains(sb, s) }) {
		out = append(out, string(SignalSameAs))
	}
	if slices.ContainsFunc(pa.Figures, func(s string) bool { return slices.Contains(pb.Figures, s) }) {
		out = append(out, string(SignalSharedFigures))
	}
	if slices.ContainsFunc(pa.Threads, func(s string) bool { return slices.Contains(pb.Threads, s) }) {
		out = append(out, string(SignalSameThread))
	}
	return out
}

// sharesLanguage reports whether two language sets have a language in
// common. An entity named in no known language shares none: the pair is
// then treated as cross-language, the careful side.
func sharesLanguage(a, b []string) bool {
	return slices.ContainsFunc(a, func(l string) bool { return slices.Contains(b, l) })
}

// need is how many signals a pair needs: two for a cross-language pair
// of people (ADR-087), one otherwise.
func need(c *cand) int {
	if c.Namespace == "person" && c.CrossLanguage {
		return 2
	}
	return 1
}

// screen sets the reason of every pair that cannot merge whatever the
// model says, and returns the pairs worth asking about: those with the
// score a merge needs (a lexical match, or a cosine at the auto
// threshold). The strongest come first.
func (st *state) screen(cfg Config, cands []*cand) []*cand {
	var ask []*cand
	for _, c := range cands {
		if c.Method == "vector" && c.Cosine < cfg.AutoThreshold {
			c.Reason = fmt.Sprintf("cosine %.2f is below the auto threshold %.2f", c.Cosine, cfg.AutoThreshold)
			continue
		}
		ask = append(ask, c)
	}
	slices.SortStableFunc(ask, func(x, y *cand) int { return cmp.Compare(y.score, x.score) })
	return ask
}

// adjudicate asks the model about the pairs, a batch at a time, and
// records the verdicts. A failed call leaves its pairs without one.
func (st *state) adjudicate(ctx context.Context, adj Adjudicator, cfg Config, ask []*cand, rep *Report) {
	for i := 0; i < len(ask); i += cfg.Batch {
		batch := ask[i:min(i+cfg.Batch, len(ask))]
		briefs := make([]Brief, len(batch))
		for j, c := range batch {
			briefs[j] = st.brief(c)
		}
		verdicts, err := adj.Adjudicate(ctx, briefs)
		if err != nil || len(verdicts) != len(batch) {
			why := fmt.Sprintf("the model returned %d verdicts for %d pairs", len(verdicts), len(batch))
			if err != nil {
				why = err.Error()
			}
			rep.Notes = append(rep.Notes, "adjudication failed: "+why)
			for _, c := range batch {
				c.Reason = "model unavailable"
			}
			if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
				return
			}
			continue
		}
		for j, c := range batch {
			c.Verdict = string(verdicts[j])
		}
	}
}

// brief is the pair as the model sees it: both names, their languages
// and a short passage of each.
func (st *state) brief(c *cand) Brief {
	side := func(slug, label string) Side {
		in := st.info[slug]
		s := Side{Label: label}
		if in.prof != nil {
			if len(in.prof.Langs) > 0 {
				s.Language = in.prof.Langs[0]
			}
			for _, x := range in.prof.Contexts {
				if x.Sentence == "" || len(s.Contexts) == 2 {
					continue
				}
				s.Contexts = append(s.Contexts, clip(x.Sentence, 240))
			}
		}
		return s
	}
	return Brief{Namespace: c.Namespace, A: side(c.Winner, c.WinnerLabel), B: side(c.Loser, c.LoserLabel)}
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// decide sets the outcome of one pair from its evidence and verdict.
func decide(c *cand) {
	c.Status = storage.CandidatePending
	switch Verdict(c.Verdict) {
	case VerdictSame:
		n := need(c)
		switch {
		case len(c.Signals) >= n:
			c.Status, c.Reason = storage.CandidateMerged, ""
		case n == 2:
			c.Reason = fmt.Sprintf("cross-language people need 2 corroboration signals, found %d", len(c.Signals))
		default:
			c.Reason = "no corroboration signal"
		}
	case VerdictDifferent:
		c.Status, c.Reason = storage.CandidateDistinct, "the model judged them different"
	case VerdictUnsure:
		c.Reason = "the model is unsure"
	default:
		if c.Reason == "" {
			c.Reason = "no verdict"
		}
	}
}

// apply stores every pair as pending, then merges and splits the ones
// the pass decided; the store closes a pair's row as it acts. A merge
// the store refuses leaves the pair pending with the refusal as reason.
func apply(ctx context.Context, es storage.EntityStore, cands []*cand) error {
	rows := make([]storage.MergeCandidate, len(cands))
	for i, c := range cands {
		rows[i] = c.MergeCandidate
		rows[i].Status = storage.CandidatePending
	}
	if err := es.UpsertMergeCandidates(ctx, rows); err != nil {
		return fmt.Errorf("entity merge: %w", err)
	}
	redirect := map[string]string{}
	for _, c := range cands {
		switch c.Status {
		case storage.CandidateDistinct:
			if err := es.Distinct(ctx, c.Loser, c.Winner); err != nil {
				c.Status, c.Reason = storage.CandidatePending, "could not record the split: "+err.Error()
			}
		case storage.CandidateMerged:
			loser, winner := c.Loser, root(redirect, c.Winner)
			if root(redirect, loser) != loser || winner == loser {
				c.Status, c.Reason = storage.CandidatePending, "an earlier merge of this pass joined one of them elsewhere"
				continue
			}
			err := es.Merge(ctx, loser, winner, storage.MergeSemantic)
			if err != nil {
				c.Status, c.Reason = storage.CandidatePending, "merge refused: "+err.Error()
				continue
			}
			redirect[loser] = winner
			c.Winner = winner
		}
	}
	return nil
}

// root follows the merges of this pass from slug to the entity it ends up in.
func root(redirect map[string]string, slug string) string {
	for i := 0; i < 8; i++ {
		next, ok := redirect[slug]
		if !ok {
			return slug
		}
		slug = next
	}
	return slug
}
