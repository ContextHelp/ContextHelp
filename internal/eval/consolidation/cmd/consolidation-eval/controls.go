package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	cons "github.com/ideacrafterslabs/ctxt/internal/eval/consolidation"
)

// control is a handwritten response with a known verdict: a good one the
// judge must score at least 4, a bad one it must score at most 2.
type control struct {
	ID       string `json:"id"`
	Request  string `json:"request"`
	Kind     string `json:"kind"` // good or bad
	Response string `json:"response"`
}

func controls(c config) error {
	fx, err := cons.Load(c.fixDir())
	if err != nil {
		return err
	}
	var cs []control
	b, err := os.ReadFile(filepath.Join(c.fixDir(), "controls.json")) // #nosec G304 -- fixture path
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &cs); err != nil {
		return err
	}
	reqs := map[string]cons.Request{}
	for _, r := range fx.Requests {
		reqs[r.ID] = r
	}
	deterministic(c, fx, cs, reqs)
	js, err := c.judges()
	if err != nil {
		return err
	}
	if len(js) == 0 {
		return nil
	}
	pass, total := 0, 0
	for _, j := range js {
		for _, ct := range cs {
			r, ok := reqs[ct.Request]
			if !ok {
				return fmt.Errorf("control %s: unknown request %s", ct.ID, ct.Request)
			}
			p, cut := cons.Prompt(r, ct.Response, claimsOf(fx, r))
			rub := j.Grade(context.Background(), p, cut)
			ok = (ct.Kind == "good" && rub.Structure >= 4) || (ct.Kind == "bad" && rub.Structure > 0 && rub.Structure <= 2)
			total++
			if ok {
				pass++
			}
			fmt.Printf("%-24s %-8s %-4s structure=%d flag=%s attempts=%d ok=%v %s\n", shortModel(j.Model()), ct.ID, ct.Kind, rub.Structure, rub.Flag, rub.Attempts, ok, rub.Err)
		}
	}
	fmt.Printf("controls: %d of %d as expected\n", pass, total)
	if pass != total {
		return fmt.Errorf("judge failed %d controls", total-pass)
	}
	return nil
}

// deterministic scores the controls with the deterministic checks, so a
// reader sees what they say about a response known to be good or bad.
func deterministic(c config, fx *cons.Fixtures, cs []control, reqs map[string]cons.Request) {
	text, urls, err := loadCorpus(c, fx)
	if err != nil {
		fmt.Println("deterministic checks skipped:", err)
		return
	}
	ix := cons.NewIndex(fx.Docs, text, urls)
	for _, ct := range cs {
		r := reqs[ct.Request]
		s := fx.ScoreRequest(ix, r, cons.Response{Surface: "control", Text: ct.Response})
		surfaced := 0
		for _, rel := range s.Relations {
			if rel.Surfaced {
				surfaced++
			}
		}
		fmt.Printf("deterministic %-3s %-4s recall=%.2f precision=%.2f authored=%d lang=%q statements=%d credited=%d relations=%d/%d timeline=%v\n",
			ct.ID, ct.Kind, s.Recall, s.Precision, s.AuthoredN, s.AuthorLang, s.Statements, s.Credited, surfaced, len(s.Relations), s.Timeline)
	}
}
