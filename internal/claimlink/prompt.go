package claimlink

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Relation is what the model says of a pair of claims. The model never
// says which is newer: code decides that from the as_of dates.
type Relation string

// The relations a model may answer with.
const (
	RelDuplicates  Relation = "duplicates"
	RelComplements Relation = "complements"
	RelSupersedes  Relation = "supersedes"
	RelContradicts Relation = "contradicts"
	RelUnrelated   Relation = "unrelated"
)

// Verdict is the model's answer for one pair.
type Verdict struct {
	Relation   Relation
	Confidence float64
	Reason     string
}

// Pair is two claims to judge: A is the claim of the object being
// linked, B the claim found for it.
type Pair struct {
	A, B storage.Claim
	// Cosine is the similarity of the two claims' vectors.
	Cosine float64
	// Basis is why the pair is judged (BasisCosine or BasisStructure);
	// Shared names the measurements it states different values of.
	Basis  string
	Shared []string
}

// Prompt is the request for one batch of pairs.
func Prompt(pairs []Pair) string {
	var b strings.Builder
	b.WriteString("You compare pairs of statements (claims) taken from different documents; the two may be written in different languages. " +
		"For each numbered pair, decide how B relates to A. Judge by meaning, not by wording.\n" +
		"- duplicates: A and B state the same fact (one may be a translation of the other).\n" +
		"- complements: they concern the same subject and each adds information the other lacks, with no conflict.\n" +
		"- supersedes: they give different values for the same aspect and one is an update of the other (a newer figure, status or decision). The \"as of\" dates, when shown, tell which is newer; do not say which.\n" +
		"- contradicts: they give incompatible values for the same aspect and neither is an update of the other.\n" +
		"Statements about different aspects of one subject (a price and a size, an owner and a date) never contradict each other: they complement each other or are unrelated.\n" +
		"- unrelated: none of the above.\n" +
		"A line starting with \"note:\" is a fact found by program.\n" +
		"Write each reason as one short sentence in the language of A.\n" +
		`Reply with only a JSON array, one object per pair, for example: [{"pair": 1, "relation": "duplicates", "confidence": 0.9, "reason": "Both give the year the bridge opened."}, ...]` + "\n")
	for i, p := range pairs {
		fmt.Fprintf(&b, "\nPair %d\n", i+1)
		fmt.Fprintf(&b, "A%s: %s\n", claimTag(p.A), p.A.Proposition)
		fmt.Fprintf(&b, "B%s: %s\n", claimTag(p.B), p.B.Proposition)
		if differs, a, bb := numberDiff(p.A, p.B); differs {
			fmt.Fprintf(&b, "note: the figures differ (A has %s, B has %s); that matters only when both state the same measurement\n", strings.Join(a, ", "), strings.Join(bb, ", "))
		}
	}
	return b.String()
}

// claimTag is the [lang, as of date] a claim is shown with; a date that is
// only the time the object was captured is not shown.
func claimTag(c storage.Claim) string {
	var parts []string
	if c.Lang != "" && c.Lang != "und" {
		parts = append(parts, c.Lang)
	}
	if c.AsOf != "" && c.AsOfBasis != storage.ClaimBasisCapture {
		parts = append(parts, "as of "+c.AsOf)
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, ", ") + "]"
}

var thinkRe = regexp.MustCompile(`(?s)<think>.*?</think>`)

// maxReasonRunes bounds the reason a model writes.
const maxReasonRunes = 300

// ParseVerdicts reads the model's reply to Prompt for n pairs. A pair the
// reply leaves out, or answers with a word outside the vocabulary, has no
// verdict (nil): it was not judged and is tried again later. A reply with
// no readable array is an error: nothing was decided.
func ParseVerdicts(reply string, n int) ([]*Verdict, error) {
	reply = thinkRe.ReplaceAllString(reply, "")
	start, end := strings.Index(reply, "["), strings.LastIndex(reply, "]")
	if start < 0 || end < start {
		return nil, errors.New("the reply holds no JSON array")
	}
	var items []struct {
		Pair       int             `json:"pair"`
		Relation   string          `json:"relation"`
		Confidence json.RawMessage `json:"confidence"`
		Reason     string          `json:"reason"`
	}
	if err := json.Unmarshal([]byte(reply[start:end+1]), &items); err != nil {
		return nil, fmt.Errorf("the reply is not a list of verdicts: %w", err)
	}
	out := make([]*Verdict, n)
	for _, it := range items {
		if it.Pair < 1 || it.Pair > n || out[it.Pair-1] != nil {
			continue
		}
		rel := Relation(strings.ToLower(strings.TrimSpace(it.Relation)))
		switch rel {
		case RelDuplicates, RelComplements, RelSupersedes, RelContradicts, RelUnrelated:
		default:
			continue
		}
		out[it.Pair-1] = &Verdict{Relation: rel, Confidence: parseConfidence(it.Confidence), Reason: clip(strings.TrimSpace(it.Reason), maxReasonRunes)}
	}
	return out, nil
}

// defaultConfidence stands for a confidence the model did not give.
const defaultConfidence = 0.5

func parseConfidence(raw json.RawMessage) float64 {
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return defaultConfidence
		}
		if _, err := fmt.Sscanf(strings.TrimSpace(s), "%f", &f); err != nil {
			return defaultConfidence
		}
	}
	if f < 0 || f > 1 {
		return defaultConfidence
	}
	return f
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
