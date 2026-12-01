package entitymerge_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
)

type genFunc func(context.Context, string) (string, error)

func (f genFunc) Generate(ctx context.Context, p string) (string, error) { return f(ctx, p) }

func TestParseVerdicts(t *testing.T) {
	same, diff, unsure := entitymerge.VerdictSame, entitymerge.VerdictDifferent, entitymerge.VerdictUnsure
	for _, c := range []struct {
		name, reply string
		n           int
		want        []entitymerge.Verdict
	}{
		{"plain", `[{"pair":1,"verdict":"same"},{"pair":2,"verdict":"different"}]`, 2, []entitymerge.Verdict{same, diff}},
		{"prose and fences around", "Here:\n```json\n[{\"pair\": 2, \"verdict\": \"Same\"}]\n```", 2, []entitymerge.Verdict{unsure, same}},
		{"reasoning block", "<think>[1] maybe</think>[{\"pair\":1,\"verdict\":\"different\"}]", 1, []entitymerge.Verdict{diff}},
		{"unknown word and out of range", `[{"pair":1,"verdict":"maybe"},{"pair":9,"verdict":"same"},{"pair":0,"verdict":"same"}]`, 1, []entitymerge.Verdict{unsure}},
		{"empty list", `[]`, 2, []entitymerge.Verdict{unsure, unsure}},
	} {
		got, err := entitymerge.ParseVerdicts(c.reply, c.n)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "I cannot tell", `{"pair":1}`, `[{"pair":"one"}]`} {
		if _, err := entitymerge.ParseVerdicts(bad, 1); err == nil {
			t.Errorf("ParseVerdicts(%q) = nil error, want one: nothing was decided", bad)
		}
	}
}

func TestLLMAdjudicatorAsksOnceWithBothSidesAndTheirContexts(t *testing.T) {
	var prompts []string
	adj := entitymerge.LLMAdjudicator{LLM: genFunc(func(_ context.Context, p string) (string, error) {
		prompts = append(prompts, p)
		return `[{"pair":1,"verdict":"same"},{"pair":2,"verdict":"different"}]`, nil
	})}
	briefs := []entitymerge.Brief{
		{Namespace: "place", A: entitymerge.Side{Label: "Germany", Language: "en", Contexts: []string{"Germany borders France."}},
			B: entitymerge.Side{Label: "Allemagne", Language: "fr", Contexts: []string{"L'Allemagne touche la France."}}},
		{Namespace: "org", A: entitymerge.Side{Label: "Orange"}, B: entitymerge.Side{Label: "Orange"}},
	}
	got, err := adj.Adjudicate(context.Background(), briefs)
	if err != nil || !slices.Equal(got, []entitymerge.Verdict{entitymerge.VerdictSame, entitymerge.VerdictDifferent}) {
		t.Fatalf("Adjudicate = %v, %v", got, err)
	}
	if len(prompts) != 1 {
		t.Fatalf("%d model calls for one batch", len(prompts))
	}
	for _, want := range []string{"Pair 1 (kind: place)", "A: Germany [en]", "B: Allemagne [fr]", "L'Allemagne touche la France.", "Pair 2 (kind: org)", `"verdict"`} {
		if !strings.Contains(prompts[0], want) {
			t.Errorf("prompt lacks %q:\n%s", want, prompts[0])
		}
	}
	boom := entitymerge.LLMAdjudicator{LLM: genFunc(func(context.Context, string) (string, error) { return "", errors.New("down") })}
	if _, err := boom.Adjudicate(context.Background(), briefs); err == nil {
		t.Error("a failing model gave no error")
	}
	if out, err := adj.Adjudicate(context.Background(), nil); err != nil || out != nil {
		t.Errorf("no pairs: %v, %v; want no call", out, err)
	}
}
