package rederive

import (
	"context"
	"fmt"
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// UnknownLanguage is the language key of a document whose language is not
// detected (short, mixed or outside the supported set).
const UnknownLanguage = "unknown"

// Plan is the dry run of a run: what is stale, by changed step and by the
// language of the document, and what a language filter would select.
type Plan struct {
	Target string `json:"target"`
	// Stale counts the stale objects a run may re-derive.
	Stale int `json:"stale"`
	// Stamped counts the stale objects a run would only stamp current: the
	// change applies nothing to them.
	Stamped int `json:"stamped,omitempty"`
	// Selected counts the part of Stale the language filter selects.
	Selected   int            `json:"selected"`
	ByLanguage map[string]int `json:"by_language"`
	// ByStep is language counts per changed step; an object counts under
	// every step it is re-derived for.
	ByStep   map[string]map[string]int `json:"by_step"`
	Deferred []upgrade.Deferred        `json:"deferred,omitempty"`
	// Pipelines are the stored stamps of the groups a run may re-derive.
	Pipelines []string `json:"pipelines,omitempty"`
	// Links previews the knowledge steps (claim links, entity merge pass)
	// the run adds; nil without a Knowledge.
	Links *LinkPlan `json:"links,omitempty"`
}

// languageOf is the detected language code of an object's text.
func (j *Job) languageOf(ctx context.Context, id string) (string, error) {
	lang, _, err := j.textLanguage(ctx, id)
	return lang, err
}

// textLanguage is the detected language code and the text of an object.
func (j *Job) textLanguage(ctx context.Context, id string) (string, string, error) {
	text, err := j.Text(ctx, id)
	if err != nil {
		return "", "", err
	}
	if d := doclang.Detect(text); d.Known() {
		return d.Code, text, nil
	}
	return UnknownLanguage, text, nil
}

// Plan reads the stale objects without changing anything: one pass over
// each runnable group, one text read per object.
func (j *Job) Plan(ctx context.Context) (Plan, error) {
	if j.Text == nil {
		return Plan{}, fmt.Errorf("rederive: plan needs a text source")
	}
	if j.Scope != nil {
		ctx = j.Scope(ctx)
	}
	groups, err := j.survey(ctx)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{
		Target:     Target(pipeline.CurrentSignatures(j.Registry)),
		ByLanguage: map[string]int{},
		ByStep:     map[string]map[string]int{},
		Deferred:   deferredOf(groups),
	}
	batch := (&run{Job: j}).batch()
	var lp *LinkPlan
	if j.Knowledge != nil {
		lp = &LinkPlan{}
		p.Links = lp
	}
	for _, g := range groups {
		switch g.kind {
		case kindStamp:
			p.Stamped += g.Objects
			continue
		case kindDefer:
			continue
		}
		if !slices.Contains(p.Pipelines, g.Pipeline) {
			p.Pipelines = append(p.Pipelines, g.Pipeline)
		}
		cursor := storage.RederiveCursor{}
		for {
			page, err := j.Store.ListRederivable(ctx, storage.RederiveQuery{
				Pipeline: g.Pipeline, Sig: g.Sig, Target: g.target, After: cursor, Limit: batch})
			if err != nil {
				return Plan{}, fmt.Errorf("list stale objects: %w", err)
			}
			if len(page) == 0 {
				break
			}
			for _, o := range page {
				cursor = storage.RederiveCursor{Tries: o.Tries, ID: o.ID}
				lang, text, err := j.textLanguage(ctx, o.ID)
				if err != nil {
					return Plan{}, fmt.Errorf("read text of %s: %w", o.ID, err)
				}
				p.Stale++
				p.ByLanguage[lang]++
				selected := len(j.Languages) == 0 || slices.Contains(j.Languages, lang)
				if selected {
					p.Selected++
				}
				if lp != nil && selected {
					if slices.Contains(g.ran, stepClaimExtractor) {
						lp.ObjectsWithoutClaims++
						lp.ExtractionCalls += claimWindows(text)
					}
					if slices.Contains(g.ran, stepEntityExtractor) {
						lp.ExtractionCalls++
					}
				}
				for _, st := range g.steps {
					if p.ByStep[st] == nil {
						p.ByStep[st] = map[string]int{}
					}
					p.ByStep[st][lang]++
				}
			}
		}
	}
	if lp != nil {
		if err := j.planLinks(ctx, lp, j.keepsLanguage); err != nil {
			return Plan{}, fmt.Errorf("plan knowledge steps: %w", err)
		}
	}
	return p, nil
}

// keepsLanguage reports whether the language filter keeps an object.
func (j *Job) keepsLanguage(ctx context.Context, id string) (bool, error) {
	if len(j.Languages) == 0 {
		return true, nil
	}
	lang, err := j.languageOf(ctx, id)
	if err != nil {
		return false, err
	}
	return slices.Contains(j.Languages, lang), nil
}
