package content

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// slotAnswer is one slot of the model's reply.
type slotAnswer struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	SourceID string `json:"source_id"`
	Quote    string `json:"quote"`
}

// parseSlotReply reads the slot document out of a model reply, tolerating
// a code fence or prose around the object.
func parseSlotReply(reply string) (map[string]slotAnswer, error) {
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("%w: no JSON object", ErrBadReply)
	}
	var doc struct {
		Slots []slotAnswer `json:"slots"`
	}
	if err := json.Unmarshal([]byte(reply[start:end+1]), &doc); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBadReply, err)
	}
	out := make(map[string]slotAnswer, len(doc.Slots))
	for _, a := range doc.Slots {
		if _, dup := out[a.Name]; !dup {
			out[a.Name] = a
		}
	}
	return out, nil
}

// valueInQuote reports whether value occurs in quote after the same
// normalisation as the quote check: the value must be backed by the very
// span that was verified, not merely sit beside a real one.
func valueInQuote(value, quote string) bool {
	v := normalize(value)
	return v != "" && strings.Contains(normalize(quote), v)
}

// fill runs a template: the model proposes a value, a source and a quote
// per slot, and a slot is filled only when the source is one the model
// was given and the quote occurs in that source's text (after whitespace
// and case normalisation). Every other slot stays [[UNFILLED: name]].
func (e Engine) fill(ctx context.Context, req Request, res *Result, used []packed) (*Result, error) {
	tpl, err := ParseTemplate(req.Template)
	if err != nil {
		return nil, err
	}
	reply, err := e.Gen.Generate(ctx, buildFillPrompt(tpl, used, req.Template))
	if err != nil {
		return e.failed(res, Input{Request: req}, err)
	}
	res.Model = e.Gen.Name()
	answers, err := parseSlotReply(reply)
	if err != nil {
		return nil, err
	}

	text := make(map[string]string, len(used))
	for _, u := range used {
		text[u.obj.ID] = u.full
		res.Sources = append(res.Sources, Source{ID: u.obj.ID})
	}
	cited := map[string]bool{}
	values := map[string]string{}
	var strict []string
	for _, s := range tpl.Slots {
		sr := SlotResult{Slot: s.Name, Status: SlotUnfilled, Required: s.Required}
		if a, ok := answers[s.Name]; ok {
			src, inScope := text[a.SourceID]
			if inScope && quoteMatches(src, a.Quote) && valueInQuote(a.Value, a.Quote) {
				sr = SlotResult{
					Slot: s.Name, Value: a.Value, SourceID: a.SourceID, Quote: a.Quote,
					Status: SlotFilled, Required: s.Required,
				}
				values[s.Name] = a.Value
				cited[a.SourceID] = true
			}
		}
		if sr.Status == SlotUnfilled {
			res.Unfilled = append(res.Unfilled, s.Name)
			if s.Required {
				strict = append(strict, s.Name)
			}
		}
		res.Slots = append(res.Slots, sr)
	}
	for i := range res.Sources {
		res.Sources[i].Cited = cited[res.Sources[i].ID]
	}
	if req.Options.Strict && len(strict) > 0 {
		return nil, &UnfilledError{Slots: strict}
	}
	res.Body = tpl.Render(values)
	res.Format = fillFormat(req.Options.Format, tpl.Format)
	return res, nil
}

// fillFormat is the format of a template run: an explicit one, else the
// template's own, else markdown.
func fillFormat(explicit, fromTemplate string) string {
	switch {
	case explicit != "":
		return explicit
	case fromTemplate != "":
		return fromTemplate
	}
	return FormatMarkdown
}
