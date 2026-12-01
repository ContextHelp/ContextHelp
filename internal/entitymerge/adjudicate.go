package entitymerge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Generator is the text model an LLMAdjudicator asks.
type Generator interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

// LLMAdjudicator is an Adjudicator over a text model: one call carries a
// batch of pairs and the model answers each with same, different or
// unsure.
type LLMAdjudicator struct{ LLM Generator }

var _ Adjudicator = LLMAdjudicator{}

// Prompt is the request for one batch.
func Prompt(briefs []Brief) string {
	var b strings.Builder
	b.WriteString("Decide for each numbered pair whether A and B name the same real-world thing. " +
		"The names may be written in different languages. Judge by what each passage says, not by how alike the names look.\n" +
		"- same: they are certainly one thing (a translation or a spelling variant of one name).\n" +
		"- different: they are two things that share or resemble a name (two places called Paris, a company and a fruit).\n" +
		"- unsure: the texts do not decide it.\n" +
		`Reply with only a JSON array, one object per pair: [{"pair": 1, "verdict": "same"}, ...].` + "\n")
	for i, br := range briefs {
		fmt.Fprintf(&b, "\nPair %d (kind: %s)\n", i+1, br.Namespace)
		for _, s := range []struct {
			tag  string
			side Side
		}{{"A", br.A}, {"B", br.B}} {
			lang := ""
			if s.side.Language != "" {
				lang = " [" + s.side.Language + "]"
			}
			fmt.Fprintf(&b, "%s: %s%s\n", s.tag, s.side.Label, lang)
			for _, c := range s.side.Contexts {
				fmt.Fprintf(&b, "  - %s\n", c)
			}
		}
	}
	return b.String()
}

var thinkRe = regexp.MustCompile(`(?s)<think>.*?</think>`)

// ParseVerdicts reads the model's reply to Prompt: a JSON array of
// {pair, verdict}. A pair the reply leaves out, or answers with anything
// but the three words, is unsure. A reply with no readable array is an
// error: nothing was decided.
func ParseVerdicts(reply string, n int) ([]Verdict, error) {
	reply = thinkRe.ReplaceAllString(reply, "")
	start, end := strings.Index(reply, "["), strings.LastIndex(reply, "]")
	if start < 0 || end < start {
		return nil, errors.New("the reply holds no JSON array")
	}
	var items []struct {
		Pair    int    `json:"pair"`
		Verdict string `json:"verdict"`
	}
	if err := json.Unmarshal([]byte(reply[start:end+1]), &items); err != nil {
		return nil, fmt.Errorf("the reply is not a list of verdicts: %w", err)
	}
	out := make([]Verdict, n)
	for i := range out {
		out[i] = VerdictUnsure
	}
	for _, it := range items {
		if it.Pair < 1 || it.Pair > n {
			continue
		}
		switch v := Verdict(strings.ToLower(strings.TrimSpace(it.Verdict))); v {
		case VerdictSame, VerdictDifferent, VerdictUnsure:
			out[it.Pair-1] = v
		}
	}
	return out, nil
}

// Adjudicate implements Adjudicator.
func (a LLMAdjudicator) Adjudicate(ctx context.Context, briefs []Brief) ([]Verdict, error) {
	if len(briefs) == 0 {
		return nil, nil
	}
	reply, err := a.LLM.Generate(ctx, Prompt(briefs))
	if err != nil {
		return nil, err
	}
	return ParseVerdicts(reply, len(briefs))
}
