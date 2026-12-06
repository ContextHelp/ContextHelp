package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrBadReply means the model did not answer in the shape it was asked
// for (the titled JSON envelope).
var ErrBadReply = errors.New("the model's reply is not usable")

// Limits of a titled result.
const (
	maxTopics   = 2
	maxTitleLen = 200
)

// envelope is the JSON object a titled generation asks the model for.
type envelope struct {
	Title  string `json:"title"`
	Topics []struct {
		Topic         string   `json:"topic"`
		Justification string   `json:"justification"`
		Refs          []string `json:"refs"`
	} `json:"topics"`
	Body string `json:"body"`
}

// parseEnvelope reads the envelope out of a model reply, tolerating a
// code fence or prose around the object.
func parseEnvelope(reply string) (envelope, error) {
	var env envelope
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return env, fmt.Errorf("%w: no JSON object", ErrBadReply)
	}
	if err := json.Unmarshal([]byte(reply[start:end+1]), &env); err != nil {
		return env, fmt.Errorf("%w: %w", ErrBadReply, err)
	}
	if strings.TrimSpace(env.Body) == "" {
		return env, fmt.Errorf("%w: empty body", ErrBadReply)
	}
	return env, nil
}

// cleanTitle is a one-line title of bounded length.
func cleanTitle(t string) string {
	t = strings.Join(strings.Fields(t), " ")
	if r := []rune(t); len(r) > maxTitleLen {
		t = string(r[:maxTitleLen])
	}
	return t
}

// enforceTopics keeps the topics that carry a justification and cite at
// least one object in scope (refs outside it are removed), and at most
// two, the best supported first: more refs, then the longer justification.
func enforceTopics(env envelope, inScope func(string) bool) []Topic {
	var out []Topic
	for _, t := range env.Topics {
		name, why := strings.TrimSpace(t.Topic), strings.TrimSpace(t.Justification)
		var refs []string
		for _, r := range t.Refs {
			if r = strings.TrimSpace(r); inScope(r) && !slices.Contains(refs, r) {
				refs = append(refs, r)
			}
		}
		if name == "" || why == "" || len(refs) == 0 {
			continue
		}
		out = append(out, Topic{Name: name, Justification: why, Refs: refs})
	}
	slices.SortStableFunc(out, func(a, b Topic) int {
		if d := len(b.Refs) - len(a.Refs); d != 0 {
			return d
		}
		return len(b.Justification) - len(a.Justification)
	})
	if len(out) > maxTopics {
		out = out[:maxTopics]
	}
	return out
}
